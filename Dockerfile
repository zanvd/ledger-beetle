FROM golang:1.25-bookworm AS builder

WORKDIR /app

COPY src/go.mod src/go.sum ./
RUN go mod download

COPY src .
RUN GOOS=linux go build -o /app/bin/http-api .

FROM debian:bookworm-slim

WORKDIR /app/bin/

COPY --from=builder /app/bin/http-api .

EXPOSE 8080

CMD ["./http-api"]
