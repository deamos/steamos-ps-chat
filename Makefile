.PHONY: build-daemon build-spike test-go test-py test-ui build-ui package clean

build-daemon:
	mkdir -p bin
	cd daemon && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../bin/ps5-chat-daemon ./cmd/ps5-chat-daemon

build-spike:
	mkdir -p bin
	cd daemon && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o ../bin/psn-spike ./cmd/psn-spike

test-go:
	cd daemon && go test -v -race -timeout 30s ./...

test-py:
	python3 -m unittest discover -s tests -p "test_*.py" -v

test-ui:
	pnpm test

build-ui:
	pnpm run build

package: build-daemon build-ui
	bash scripts/package-release.sh

clean:
	rm -rf bin dist ps5-chat-*.zip ps5-chat-*.sha256
