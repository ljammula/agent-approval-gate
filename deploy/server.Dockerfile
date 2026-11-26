FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG BINARY=./examples/delivery/cmd/delivery-server
RUN CGO_ENABLED=0 go build -o /out/server ${BINARY}
FROM alpine:3.22
COPY --from=build /out/server /server
# The demo's dev tokens are built into the image, so the demo works on any Docker host (a VM-backed
# Docker cannot always see the checkout to bind-mount it). A real deployment mounts its own
# secret at AAG_DEV_TOKENS or uses another Authenticator.
ARG TOKENS=examples/delivery/tokens.dev.json
COPY ${TOKENS} /etc/aag/tokens.dev.json
ENTRYPOINT ["/server"]
