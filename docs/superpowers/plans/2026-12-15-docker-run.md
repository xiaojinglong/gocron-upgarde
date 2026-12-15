# Single-container Docker Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A non-root full scheduler starts with just two persistent volumes and external SQL, including offline node issuance.

**Architecture:** Opt in via the scheduler image only. Initialize a private credential directory on empty configuration volumes, reuse complete externally supplied TLS credentials, and fail closed on identity loss. Use Docker's existing tmpfs for request-scoped compiler data.

**Tech Stack:** Go 1.27 crypto/x509, Docker, MySQL, PostgreSQL, Bash, GitHub Actions.

---

### 1. Identity and startup
- [ ] Add `cmd/gocron/docker_identity_test.go`: `go test ./cmd/gocron -run DockerIdentity` must detect incomplete or mutated state, expiry and non-idempotent creation.
- [ ] Implement `configureDockerIdentity(conf string) error` in `cmd/gocron/docker_identity.go`, call before `initModule()` in `cmd/gocron/gocron.go`. Set only automatic credentials when no external TLS is supplied. Run tests again.

### 2. Offline builder
- [ ] Reproduce `node builder requires a tmpfs-backed temporary directory` with no additional mounts. Test AMD64 and ARM64 via `/dev/shm` in a 64 MiB container.
- [ ] Configure only the scheduler stage in `Dockerfile`, retaining support for a caller-mounted tmpfs. Run `docker build --target scheduler -t gocron-run:verify .` and verify the binaries, owner and permissions.

### 3. Acceptance
- [ ] Run `go test -count=1 ./...`, `go vet ./...`, isolated installation on MySQL 5.7, 8.4 and PostgreSQL, admin status, CAPTCHA, HTTP scheduling, credential reuse and invalid state rejection. Verify real node signing and Shell RPC in isolated fixtures.
- [ ] Verify startup with externally mounted credentials and with the native binary. Record actual results, not inferred coverage.

### 4. Distribution
- [ ] Add `.github/workflows/docker.yml` with test/build gates and controlled GHCR publishing. Check provenance, licensing, repository permissions and workflow syntax. Do not announce a public image without an unauthenticated pull test.
- [ ] Update `README.md` and `docs/install-docker.md` with tested commands, backup/recovery, limitations, and verification results. Review diff and commit only task files.
