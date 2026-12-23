FROM node:22-alpine AS frontend
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS backend
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /app/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o domain-manager .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
RUN mkdir -p /app/data
COPY --from=backend /app/domain-manager .
ENV GIN_MODE=release
ENV PORT=8080
ENV DB_PATH=/app/data/domain.db
EXPOSE 8080
VOLUME ["/app/data"]
ENTRYPOINT ["./domain-manager"]
