FROM node:24-alpine AS frontend
WORKDIR /src/web/vue
COPY web/vue/package.json web/vue/package-lock.json ./
RUN npm ci
COPY LICENSE NOTICE /src/
COPY docs/licenses/npm/NOTICES.txt /src/docs/licenses/npm/NOTICES.txt
COPY web/vue/ ./
RUN npm run build

FROM golang:1.27-alpine AS builder
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go install github.com/rakyll/statik@v0.1.6
COPY cmd/ ./cmd/
COPY LICENSE NOTICE THIRD_PARTY_NOTICES.md notices.go ./
COPY docs/licenses/go/ ./docs/licenses/go/
COPY internal/ ./internal/
COPY web/public/ ./web/public/
COPY --from=frontend /src/web/vue/dist/ ./web/public/
ARG APP_VERSION=1.5.3
RUN go generate ./cmd/gocron && \
    go build -mod=readonly -trimpath -ldflags "-X main.AppVersion=${APP_VERSION}" -o /out/gocron ./cmd/gocron && \
    go build -mod=readonly -trimpath -o /out/gocron-node ./cmd/node && \
    go build -mod=readonly -trimpath -o /out/node-bundle-build ./cmd/node-bundle-build
RUN for arch in amd64 arm64; do \
      GOOS=linux GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false -o "/tmp/node-$arch" ./cmd/node || exit 1; \
    done

FROM alpine:3.24 AS runtime
RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g 10001 -S app && adduser -u 10001 -S -G app app && \
    mkdir -p /app/conf /app/log && chown -R app:app /app
WORKDIR /app
COPY LICENSE NOTICE THIRD_PARTY_NOTICES.md /usr/share/doc/gocron/
COPY docs/licenses/ /usr/share/doc/gocron/docs/licenses/
COPY docs/changes.md /usr/share/doc/gocron/docs/changes.md
USER app

FROM runtime AS node
USER root
RUN apk add --no-cache bash && mkdir -m 0700 /app/node-state && chown app:app /app/node-state
COPY --from=builder /out/gocron-node /app/gocron-node
USER app
EXPOSE 5921
ENTRYPOINT ["/app/gocron-node"]

FROM runtime AS scheduler
ENV GOCRON_DOCKER_AUTO_TLS=1
LABEL org.opencontainers.image.source="https://github.com/xiaojinglong/gocron-upgarde"
COPY --from=builder /out/gocron /app/gocron
COPY --from=builder /out/node-bundle-build /app/node-bundle-build
COPY --from=builder /usr/local/go /usr/local/go
COPY --from=builder /go/pkg/mod /opt/gocron-go-mod
COPY --from=builder /root/.cache/go-build /opt/gocron-go-cache
COPY --from=builder /src/go.mod /src/go.sum /opt/gocron-node-src/
COPY --from=builder /src/LICENSE /src/NOTICE /src/THIRD_PARTY_NOTICES.md /src/notices.go /opt/gocron-node-src/
COPY --from=builder /src/docs/licenses/go /opt/gocron-node-src/docs/licenses/go
COPY --from=builder /src/cmd/node /opt/gocron-node-src/cmd/node
COPY --from=builder /src/internal/modules /opt/gocron-node-src/internal/modules
EXPOSE 5920
HEALTHCHECK --interval=15s --timeout=4s --start-period=10s --retries=4 CMD wget -q -O /dev/null http://127.0.0.1:5920/api/install/status || exit 1
ENTRYPOINT ["/app/gocron", "web"]
