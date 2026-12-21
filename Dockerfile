# Build a static binary, then ship it on distroless.
#
# The image carries no shell and no package manager. This service holds no
# keys and moves no funds, but it does publish figures under Wayfare's name,
# and the smallest possible surface is the cheapest way to keep it that way.

# golang:1.27.5-alpine, pinned by digest so the same commit builds against the
# same bytes. The tag stays in the reference — Dependabot's docker ecosystem
# uses it to know which release to move to (.github/dependabot.yml) — and the
# digest is what actually fixes the image.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build

# Provenance stamps passed as build args so the build works without .git in
# the build context (issue #1068). Empty values leave the binary unstamped,
# which is what an unstamped local `docker build` should report.
ARG CODE_COMMIT=
ARG DATA_COMMIT=

WORKDIR /src

# Package install first, before any COPY, so a source-only change does not
# re-run it (issue #1067). git is used only to compute the default stamp values
# when the build args are not supplied; it is not shipped in the final image.
RUN apk add --no-cache git

# Dependencies next, so a source-only change does not refetch them.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Same recipe as `make build-reproducible` and the CI reproducible-build job
# (scripts/build-reproducible.sh), with provenance stamped via the build args
# above so /healthz and `wayfared -version` report the same pair (issues #576,
# #707, #1068). CGO off for a static binary; distroless/static has no libc.
RUN CODE_COMMIT="$CODE_COMMIT" DATA_COMMIT="$DATA_COMMIT" \
    ./scripts/build-reproducible.sh /out/wayfared ./cmd/wayfared

# gcr.io/distroless/static-debian12:nonroot, pinned by digest for the same
# reason: a tag is a mutable pointer, and the runtime image is the artifact
# the scans in CI describe.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=build /out/wayfared /wayfared

# No default data directory, deliberately.
#
# Pointing WAYFARE_DATA_DIR at /data here would make the image crash on any
# host without a disk attached: the store opens by creating the directory, and
# a read-only filesystem fails that at startup. Left empty, the binary serves
# the history embedded at build time, which is the correct behaviour for an
# ephemeral host and the common case for this image.
#
# A deployment with a persistent disk sets WAYFARE_DATA_DIR itself and gets a
# writable store, with no change here.

EXPOSE 8080
USER nonroot:nonroot

# The runtime image is distroless, so the probe is the binary itself.
# 30s matches the documented probe interval in docs/deployment.md.
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD ["/wayfared", "-healthcheck"]

ENTRYPOINT ["/wayfared"]

# Defaults chosen so the image is correct with no arguments, because the
# platforms that run it are the ones most likely to get arguments wrong.
#
#   -addr 0.0.0.0:8080  bind all interfaces; localhost is unreachable from
#                       outside a container
#   -schedule=0         do not measure here. A host that sleeps produces a
#                       history full of holes, so the measure workflow is the
#                       clock. Drop this on an always-on instance.
#   -history-first      serve the embedded chain; ?live=1 measures on demand
#
# Overridable as usual: `docker run image -verify-store -data /data` replaces
# these entirely, which is what CI does.
CMD ["-addr", "0.0.0.0:8080", "-schedule=0", "-history-first"]
