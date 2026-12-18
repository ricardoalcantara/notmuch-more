TAILWIND_VERSION := v4.3.5
TAILWIND_SHA256  := e47695cee3f0d90623a91f3939b08bdee610eb5ad99340adff9d4145b284d6cc
TAILWIND         := bin/tailwindcss-$(TAILWIND_VERSION)
IMAGE            ?= notmuch-more:dev

.PHONY: all css build test vet image runtime-image fixtures dev-index run clean

all: css build

$(TAILWIND):
	mkdir -p bin
	curl -fsSL -o $@.tmp https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/tailwindcss-linux-x64
	echo "$(TAILWIND_SHA256)  $@.tmp" | sha256sum -c -
	chmod +x $@.tmp && mv $@.tmp $@

css: $(TAILWIND)
	$(TAILWIND) -i web/tailwind/input.css -o internal/web/static/app.css --minify

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o notmuch-more ./cmd/notmuch-more

test:
	go test ./...

vet:
	go vet ./...

image:
	docker build -t $(IMAGE) .

runtime-image:
	docker build --target runtime -t notmuch-more:runtime .

# Generates a fixture Maildir in dev/mail (refuses to overwrite an existing one).
fixtures:
	go run testdata/mk-fixtures.go dev/mail

dev-index: runtime-image
	scripts/dev-index.sh

# Run the image the way production does (read-only, uid 1000, no caps) against dev/mail.
run:
	docker run --rm --name notmuch-more-dev --read-only --tmpfs /tmp --cap-drop ALL \
	  --security-opt no-new-privileges -u $$(id -u):$$(id -g) \
	  -e MAILVIEW_ACCOUNT_TAGS=yahoo,proton \
	  -p 127.0.0.1:8080:8080 -v $$PWD/dev/mail:/mail:ro $(IMAGE)

clean:
	rm -f notmuch-more internal/web/static/app.css
