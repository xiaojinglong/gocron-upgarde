GO111MODULE=on
GOEXE := $(shell go env GOEXE)
VERSION ?= v1.5.3

.PHONY: build
build: gocron node

.PHONY: source
source: install-vue
	$(MAKE) build

.PHONY: build-race
build-race: enable-race build

.PHONY: run
run: gocron
	./bin/gocron web --host 127.0.0.1 -e dev

.PHONY: run-race
run-race: enable-race run

.PHONY: gocron
gocron: statik
	go build -mod=readonly -trimpath $(RACE) -o bin/gocron$(GOEXE) ./cmd/gocron

.PHONY: node
node:
	go build -mod=readonly -trimpath $(RACE) -o bin/gocron-node$(GOEXE) ./cmd/node

.PHONY: test
test:
	go test $(RACE) ./...

.PHONY: test-race
test-race: enable-race test

.PHONY: enable-race
enable-race:
	$(eval RACE = -race)

.PHONY: package
package: statik
	bash ./package.sh -v "$(VERSION)"

.PHONY: release
release: install-vue
	$(MAKE) package VERSION="$(VERSION)"

.PHONY: package-all
package-all: statik
	bash ./package.sh -v "$(VERSION)" -p 'linux darwin windows' -a amd64

.PHONY: build-vue
build-vue:
	cd web/vue && npm run build
	cp web/public/robots.txt web/vue/dist/robots.txt

.PHONY: install-vue
install-vue:
	cd web/vue && npm ci

.PHONY: run-vue
run-vue:
	cd web/vue && npm run dev

.PHONY: statik
statik: build-vue
	go run -mod=readonly github.com/rakyll/statik -src=web/vue/dist -dest=internal -f

.PHONY: lint
lint:
	golangci-lint run

.PHONY: clean
clean:
	rm bin/gocron
	rm bin/gocron-node
