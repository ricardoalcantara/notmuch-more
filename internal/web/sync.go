package web

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The Sync button never runs anything itself. It only writes a request file
// into MAILVIEW_SYNC_DIR; something on the host (e.g. a systemd path unit)
// sees it, deletes it, runs the mail sync and writes the status file:
//
//	<dir>/request  written by the app:  requested=<unix time>
//	<dir>/status   written by the host: started=<unix> / finished=<unix> / result=<word>
//
// The page polls /sync/status and reloads once a sync that started after the
// click has finished.

const (
	syncRequestFile = "request"
	syncStatusFile  = "status"
	syncMinInterval = 10 * time.Second
)

// syncStatus is the JSON of /sync/status and of POST /sync.
type syncStatus struct {
	Pending   bool   `json:"pending"`   // a request is waiting for the host
	Requested int64  `json:"requested"` // when that request was made
	Started   int64  `json:"started"`   // last sync start (host clock)
	Finished  int64  `json:"finished"`  // last sync end; < Started while running
	Result    string `json:"result"`    // e.g. "success", "exit-code"
	Now       int64  `json:"now"`
}

type syncState struct {
	mu   sync.Mutex
	last time.Time // last request written by this process
}

var syncResultRe = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// readKV reads small key=value files; anything else is ignored.
func readKV(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	kv := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(f, 4096))
	for sc.Scan() {
		if k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "="); ok {
			kv[k] = v
		}
	}
	return kv
}

func unixOf(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (s *Server) readSyncStatus() syncStatus {
	st := syncStatus{Now: s.now().Unix()}
	if kv := readKV(filepath.Join(s.cfg.SyncDir, syncStatusFile)); kv != nil {
		st.Started, st.Finished = unixOf(kv["started"]), unixOf(kv["finished"])
		if syncResultRe.MatchString(kv["result"]) {
			st.Result = kv["result"]
		}
	}
	if kv := readKV(filepath.Join(s.cfg.SyncDir, syncRequestFile)); kv != nil {
		st.Pending, st.Requested = true, unixOf(kv["requested"])
	}
	return st
}

// syncView is what the header needs to draw the button.
type syncView struct {
	Enabled bool
	Label   string // tooltip and screen-reader text
	Running bool
	Back    string // current page, for the no-JS form
}

func (s *Server) syncInfo() syncView {
	if s.cfg.SyncDir == "" {
		return syncView{}
	}
	st := s.readSyncStatus()
	v := syncView{Enabled: true, Label: "Sync now"}
	switch {
	case st.Started > st.Finished:
		v.Label, v.Running = "Syncing…", true
	case st.Finished > 0:
		ago := ageText(st.Now - st.Finished)
		if st.Result == "success" {
			v.Label = "Synced " + ago
		} else {
			v.Label = "Last sync failed, " + ago
		}
	}
	return v
}

func ageText(sec int64) string {
	switch {
	case sec < 60:
		return "just now"
	case sec < 3600:
		return fmt.Sprintf("%d min ago", sec/60)
	case sec < 86400:
		return fmt.Sprintf("%d h ago", sec/3600)
	default:
		return fmt.Sprintf("%d days ago", sec/86400)
	}
}

// sameOriginPost accepts a POST only from this app's own pages.
func (s *Server) sameOriginPost(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return o == s.appOrigin(r)
	}
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

// safeBack keeps the no-JS redirect on this site.
func safeBack(b string) string {
	if !strings.HasPrefix(b, "/") || strings.HasPrefix(b, "//") || strings.ContainsAny(b, "\\\r\n") {
		return "/"
	}
	return b
}

func (s *Server) handleSyncPost(w http.ResponseWriter, r *http.Request) {
	if s.cfg.SyncDir == "" {
		http.NotFound(w, r)
		return
	}
	if !s.sameOriginPost(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if err := s.requestSync(); err != nil {
		log.Printf("sync request: %v", err)
		http.Error(w, "Could not request a sync (is MAILVIEW_SYNC_DIR writable?)", http.StatusServiceUnavailable)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusAccepted, s.readSyncStatus())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	http.Redirect(w, r, safeBack(r.PostFormValue("back")), http.StatusSeeOther)
}

// requestSync writes the request file, at most once per syncMinInterval.
func (s *Server) requestSync() error {
	s.sync.mu.Lock()
	defer s.sync.mu.Unlock()
	now := s.now()
	if !s.sync.last.IsZero() && now.Sub(s.sync.last) < syncMinInterval {
		return nil
	}
	tmp, err := os.CreateTemp(s.cfg.SyncDir, ".request-*")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(tmp, "requested=%d\n", now.Unix())
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(s.cfg.SyncDir, syncRequestFile))
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	s.sync.last = now
	return nil
}

func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	if s.cfg.SyncDir == "" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, s.readSyncStatus())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
