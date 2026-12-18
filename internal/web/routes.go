package web

import "net/http"

// routes registers the app's routes.
func (s *Server) routes() error {
	tmpl, err := parseTemplates()
	if err != nil {
		return err
	}
	st, err := loadStatic()
	if err != nil {
		return err
	}
	s.tmpl, s.static = tmpl, st

	s.handle("GET /{$}", kindPage, s.handleIndex)
	s.handle("GET /f/html/{msg}/{part}", kindFrame, s.handleFrame)
	s.handle("GET /f/part/{msg}/{part}", kindSignedDownload, s.handlePart)
	s.handle("GET /part/{msg}/{part}", kindDownload, s.handlePart)
	s.handle("GET /view/{msg}/{part}", kindDownload, s.handleView)
	s.handle("GET /raw/{msg}", kindDownload, s.handleRaw)
	s.handle("POST /sync", kindPage, s.handleSyncPost)
	s.handle("GET /sync/status", kindPage, s.handleSyncStatus)
	s.handle("GET /static/", kindStatic, func(w http.ResponseWriter, r *http.Request) { st.handler().ServeHTTP(w, r) })
	return nil
}
