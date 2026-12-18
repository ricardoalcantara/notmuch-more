#!/bin/sh
# Build a notmuch index for the LOCAL dev copy in ./dev/mail (never the server's).
# Tags messages the way a typical sync job does (by account path).
set -eu
cd "$(dirname "$0")/.."
IMAGE=${IMAGE:-notmuch-more:runtime}
[ -d dev/mail ] || { echo "dev/mail missing: run 'make fixtures' or copy a Maildir there" >&2; exit 1; }
docker run --rm -u "$(id -u):$(id -g)" -v "$PWD/dev/mail:/mail" "$IMAGE" sh -c '
  notmuch new --quiet
  notmuch tag +yahoo -inbox -unread -new -- "path:yahoo/**"
  notmuch tag +proton -inbox -unread -new -- "path:proton/**"
  echo "indexed: $(notmuch count "*") messages, $(notmuch count --output=threads "*") threads"'
