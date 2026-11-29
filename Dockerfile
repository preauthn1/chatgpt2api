# 基础镜像固定到 digest，保证构建可复现、不被可变标签替换（E-07）。
FROM --platform=$BUILDPLATFORM golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

# 白名单复制构建所需的源码，避免把构建目录里的密钥、数据库、备份带进构建层（E-09）。
COPY main.go ./
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /chatgpt2api .


FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f AS app

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 app && adduser -S -D -H -u 10001 -G app app \
    && mkdir -p /app/data && chown app:app /app/data

WORKDIR /app

COPY --from=build /chatgpt2api ./
COPY web ./web
COPY VERSION ./
# 不再把 config.example.yaml 复制成运行配置：镜像内没有任何默认管理员密钥（E-01）。
# 运行时必须挂载 config.yaml 或设置 CHATGPT2API_AUTH_KEY，否则启动失败。

ENV PORT=80
EXPOSE 80

# 非 root 运行（E-07）；Docker 默认允许容器内非 root 绑定低端口。旧 data 目录若属 root，需先 chown -R 10001:10001。
USER app

CMD ["./chatgpt2api"]
