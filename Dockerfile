FROM golang:1.26.1-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o /app/uptime-monitor ./cmd/server

FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata
RUN addgroup -S monitor && adduser -S -G monitor monitor

WORKDIR /app

COPY --from=builder /app/uptime-monitor /app/uptime-monitor

USER monitor:monitor

EXPOSE 8080

CMD ["/app/uptime-monitor"]
