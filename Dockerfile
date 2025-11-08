# syntax=docker/dockerfile:1

FROM golang:1.19 AS builder
WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/l4 ./cmd/l4
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/backend ./cmd/backend

FROM debian:bullseye-slim AS l4-control
RUN apt-get update && \
    apt-get install -y --no-install-recommends ipvsadm iproute2 iptables kmod ca-certificates && \
    rm -rf /var/lib/apt/lists/*
COPY --from=builder /out/l4 /usr/local/bin/l4
EXPOSE 80 9090
ENTRYPOINT ["/usr/local/bin/l4"]

FROM gcr.io/distroless/base-debian11 AS backend
COPY --from=builder /out/backend /backend
EXPOSE 8080
ENTRYPOINT ["/backend"]
