ARG SCHEDULER=gocron-run:verify
ARG SHELL_IMAGE=alpine:3.24
FROM ${SHELL_IMAGE} AS shell
RUN test -x /bin/bash || apk add --no-cache bash

FROM ${SCHEDULER} AS tests
USER root
WORKDIR /src
RUN --network=none --mount=type=bind,target=/src \
    CGO_ENABLED=0 GOTOOLCHAIN=local GOPROXY=off GOMODCACHE=/opt/gocron-go-mod \
    GOCACHE=/opt/gocron-go-cache /usr/local/go/bin/go test -trimpath -mod=readonly \
    -buildvcs=false -c -o /host.test ./internal/routers/host

# Only the test process needs a local node shell. Keep the real scheduler's
# entrypoint, non-root user, identity initialization and offline builder intact.
FROM ${SCHEDULER}
COPY --from=shell /bin/bash /bin/bash
COPY --from=shell /usr/lib/libreadline.so.8* /usr/lib/libncursesw.so.6* /usr/lib/
COPY --from=tests /host.test /tmp/host.test
