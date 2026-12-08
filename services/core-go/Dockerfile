# syntax=docker/dockerfile:1.7

# Builder is tag+digest pinned. The API and worker run from distroless static as
# uid/gid 65532 (nonroot); CGO is disabled so both binaries are fully static.
FROM golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .

ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" -tags netgo,osusergo -o /out/api ./cmd/api
RUN go build -trimpath -ldflags="-s -w" -tags netgo,osusergo -o /out/worker ./cmd/worker

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS api
COPY --from=builder /out/api /api
USER 65532:65532
ENTRYPOINT ["/api"]

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS worker
COPY --from=builder /out/worker /worker
USER 65532:65532
ENTRYPOINT ["/worker"]
