FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download || true
COPY . .

FROM builder AS api
RUN CGO_ENABLED=0 go build -o /out/api ./cmd/api
CMD ["/out/api"]

FROM builder AS worker
RUN CGO_ENABLED=0 go build -o /out/worker ./cmd/worker
CMD ["/out/worker"]
