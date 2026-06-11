FROM golang:1.25-alpine AS builder

RUN apk --no-cache add gcc musl-dev

WORKDIR /app

COPY src/go.mod src/go.sum ./
RUN go mod download

COPY src .
RUN GOOS=linux go build -o /app/bin/http-api .

FROM alpine:3.20

WORKDIR /app/bin/

COPY --from=builder /app/bin/http-api .

EXPOSE 8080

CMD ["./http-api"]
