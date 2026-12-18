#!/bin/sh
# Stand-in "notmuch" for local testing against an index on another machine:
# runs notmuch over SSH, inside a container if NOTMUCH_SSH_CONTAINER is set.
#
#   NOTMUCH_SSH_HOST=user@mailserver [NOTMUCH_SSH_CONTAINER=name] \
#   MAILVIEW_NOTMUCH=scripts/notmuch-ssh.sh ./notmuch-more
#   NOTMUCH_BIN=scripts/notmuch-ssh.sh go test -tags integration ./internal/nm/
#
# Only read-only subcommands are allowed. SSH joins its arguments into one
# string for the remote shell, so every argument is single-quoted here;
# otherwise a search query could run commands on the server as root.
set -eu
HOST=${NOTMUCH_SSH_HOST:?set NOTMUCH_SSH_HOST, e.g. user@mailserver}
CONTAINER=${NOTMUCH_SSH_CONTAINER:-}

case "${1:-}" in
  search|show|count) ;;
  *) echo "notmuch-ssh: refusing subcommand '${1:-}' (read-only: search, show, count)" >&2; exit 2 ;;
esac

quoted=""
for a in "$@"; do
  quoted="$quoted '$(printf '%s' "$a" | sed "s/'/'\\\\''/g")'"
done

# Reuse one SSH connection for the many short notmuch calls a page makes.
exec ssh -o BatchMode=yes -o ControlMaster=auto -o ControlPersist=120 \
  -o "ControlPath=${XDG_RUNTIME_DIR:-/tmp}/notmuch-ssh-%C" \
  "$HOST" "${CONTAINER:+docker exec -i $CONTAINER }notmuch$quoted"
