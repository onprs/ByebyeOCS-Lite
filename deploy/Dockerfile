# 阶段 1：构建内嵌 Web 控制台
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 阶段 2：编译纯 Go 无 CGO 单二进制
FROM golang:1.26-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=web-builder /src/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/byebyeocs-lite ./cmd/byebyeocs-lite

# 阶段 3：最小运行镜像
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/byebyeocs-lite /usr/local/bin/byebyeocs-lite
ENV BYEBYEOCS_LISTEN=0.0.0.0:8080 \
    BYEBYEOCS_DATA_DIR=/data
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["byebyeocs-lite"]
