# syntax=docker/dockerfile:1

# builder 固定在宿主平台运行，避免跨平台构建时全套走 QEMU 模拟；
# 目标架构由 --platform 决定，通过 TARGETARCH 显式交叉编译。
FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETARCH

# 使用阿里云 Alpine 镜像源加速
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories
RUN apk add build-base

WORKDIR /build
COPY . ./
# 如果 system 目录不存在或为空（.gitignore 排除），创建占位文件以通过 go:embed
RUN if [ ! -d system ] || [ -z "$(ls -A system 2>/dev/null)" ]; then mkdir -p system && echo "placeholder" > system/placeholder.txt; fi
# 模块源：goproxy.cn 会解析到 qiniu/电信 CDN 节点，返回的是 *.ctcdn.cn 证书，TLS 握手直接失败，
# 因此默认改用阿里云镜像源；需要时可 `--build-arg GOPROXY=https://proxy.golang.org,direct` 覆盖。
#ARG GOPROXY=https://mirrors.aliyun.com/goproxy/,direct
#RUN go env -w GO111MODULE=on && go env -w GOPROXY="${GOPROXY}"
RUN go mod tidy
RUN go mod vendor
RUN rm -f anqicms.syso
RUN GOOS=linux GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath -ldflags '-w -s' -o /build/anqicms kandaoni.com/anqicms/main

FROM alpine:latest
ARG TARGETARCH

# 使用阿里云 Alpine 镜像源加速
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories

WORKDIR /app
RUN mkdir -p -v /app/cache
RUN mkdir -p -v /app/public
COPY --from=builder /build/anqicms /app/anqicms
COPY --from=builder /build/public/static /app/public/static
COPY --from=builder /build/template /app/template
COPY --from=builder /build/locales /app/locales
COPY --from=builder /build/License /app/License
COPY --from=builder /build/clientFiles /app/clientFiles
COPY --from=builder /build/dictionary.txt /app/dictionary.txt
# getWebpPath() 按 runtime.GOARCH 查找 cwebp_linux_<arch>，须与目标架构一致
COPY --from=builder /build/source/cwebp_linux_${TARGETARCH} /app/source/
VOLUME /app/template
VOLUME /app/public
VOLUME /app/data

EXPOSE 8001
CMD ["/app/anqicms","-port", "8001"]
