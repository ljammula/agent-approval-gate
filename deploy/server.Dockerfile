FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG BINARY=./examples/delivery/cmd/delivery-server
RUN CGO_ENABLED=0 go build -o /out/server ${BINARY}
FROM alpine:3.22
COPY --from=build /out/server /server
ENTRYPOINT ["/server"]
