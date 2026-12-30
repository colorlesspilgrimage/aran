# syntax=docker/dockerfile:1
# aran — multi-stage build: Node builds the SPA, Go builds the static binaries,
# and the runtime image ships only the binaries, embedded pack fallback, and
# the built UI bundle (served by aran from ./ui/dist).

FROM node:22-alpine AS ui
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci
COPY ui/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /src/ui/dist ./ui/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/aran ./cmd/aran \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/aranctl ./cmd/aranctl

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 aran \
 && adduser -S -D -H -u 10001 -G aran aran \
 && mkdir -p /app /data \
 && chown -R aran:aran /app /data
WORKDIR /app
COPY --from=build /out/aran /usr/local/bin/aran
COPY --from=build /out/aranctl /usr/local/bin/aranctl
COPY --from=build /src/ui/dist /app/ui/dist
COPY --from=build /src/packs /app/packs
RUN chown -R aran:aran /app
USER aran
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["aran"]
CMD ["serve", "-addr", "0.0.0.0:8080", "-control", "/data/control.sqlite"]
