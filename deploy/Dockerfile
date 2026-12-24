# Builds the EZMonin server images from the repo root:
#   app: the API and the fake partner (mitra) binaries
#   web: nginx with the built web app, forwarding /api to the API

FROM node:24-bookworm-slim AS web-build
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-bookworm AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ezmonin ./cmd/ezmonin \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mitra ./cmd/mitra

FROM gcr.io/distroless/static-debian12:nonroot AS app
COPY --from=go-build /out/ /app/
WORKDIR /app
ENTRYPOINT ["/app/ezmonin"]

FROM nginx:1.29-alpine AS web
COPY deploy/web.nginx /etc/nginx/conf.d/default.conf
COPY --from=web-build /src/web/dist /usr/share/nginx/html
