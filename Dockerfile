# Builds the Go API only — see web/Dockerfile for the SvelteKit frontend.
# modernc.org/sqlite is a pure-Go driver, so no CGO/libc toolchain is needed.
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -o /nomi-api ./cmd/api

FROM alpine:3.20
COPY --from=build /nomi-api /usr/local/bin/nomi-api
EXPOSE 8080
ENTRYPOINT ["nomi-api"]
