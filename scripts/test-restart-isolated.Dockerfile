FROM golang:1.27-alpine AS compiler
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go version && go mod download
COPY cmd/gocron ./cmd/gocron
COPY LICENSE NOTICE THIRD_PARTY_NOTICES.md notices.go ./
COPY docs/licenses/go/ ./docs/licenses/go/
COPY internal ./internal
RUN go build -mod=readonly -trimpath -o /out/gocron ./cmd/gocron

FROM alpine:3.24
WORKDIR /app
COPY --from=compiler /out/gocron /app/gocron
ENTRYPOINT ["/app/gocron", "web"]
