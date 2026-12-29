FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY topology.html ./
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -o /exporter .
FROM scratch
COPY --from=build /exporter /exporter
USER 65532:65532
EXPOSE 9116
ENTRYPOINT ["/exporter"]
