# Stage 1: build the React app. `npm ci` installs exactly what package-lock.json says.
FROM node:22.23.5-alpine@sha256:1314fb30ec37592d5845e5a160d522c0e680972aa534549940b8d73bde88481a AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json web/.npmrc ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: build the Go program, with the React files embedded (go:embed).
FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /vibe-training ./cmd/vibe-training
# The final image has no shell, so make the (empty) database folder here.
RUN mkdir /data

# Stage 3: a minimal image with CA certificates and no shell, running as non-root.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=server /vibe-training /vibe-training
# The SQLite database folder, writable by the non-root user. Mount a volume
# here to keep the data when the container is removed. A bind mount keeps the
# host folder's owner, so run with --user "$(id -u):$(id -g)" (see the README).
COPY --from=server --chown=nonroot:nonroot /data /data
ENV DATABASE_PATH=/data/vibe-training.db
EXPOSE 47813
USER nonroot
ENTRYPOINT ["/vibe-training"]
