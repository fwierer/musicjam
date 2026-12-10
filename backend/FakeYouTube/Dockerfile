# Stage 1: Build the Go Fake YouTube Test API microservice
FROM golang:1.26-alpine AS builder
WORKDIR /src/fakeyoutube
COPY go.mod ./
COPY . ./
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/fake-youtube-service .

# Stage 2: Minimal runtime image
FROM alpine:3.21
WORKDIR /app
COPY --from=builder /out/fake-youtube-service /app/fake-youtube-service

ENV PORT=8085

EXPOSE 8085
CMD ["/app/fake-youtube-service"]
