FROM golang:1.26 AS builder
WORKDIR /app
COPY . .
RUN if [ ! -d vendor ]; then go mod download || true; fi

FROM builder AS api
RUN CGO_ENABLED=0 go build -o /out/api ./cmd/api
CMD ["/out/api"]

FROM builder AS worker
RUN CGO_ENABLED=0 go build -o /out/worker ./cmd/worker
CMD ["/out/worker"]
