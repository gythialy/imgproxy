FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/imgproxy .

FROM alpine:3.25
RUN adduser -D -H -u 10001 imgproxy && mkdir -p /etc/imgproxy/rules.d /var/cache/imgproxy && chown -R imgproxy /var/cache/imgproxy
COPY --from=build /out/imgproxy /usr/local/bin/imgproxy
USER imgproxy
EXPOSE 8080
ENTRYPOINT ["imgproxy", "-config", "/etc/imgproxy/config.yaml"]
