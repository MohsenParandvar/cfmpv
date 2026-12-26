FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY server ./server
COPY worker ./worker
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /cfmpv-server ./server

FROM scratch
COPY --from=build /cfmpv-server /cfmpv-server
EXPOSE 8787
USER 65534
ENTRYPOINT ["/cfmpv-server"]
