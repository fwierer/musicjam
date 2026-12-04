FROM golang:1.26-alpine AS builder
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/membership/ ./membership/
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/membership-service ./membership/cmd/service

FROM alpine:3.21
WORKDIR /app
COPY --from=builder /out/membership-service /app/membership-service
RUN mkdir -p /app/data
ENV PORT=8083 DATA_DIR=/app/data
EXPOSE 8083
CMD ["/app/membership-service"]
