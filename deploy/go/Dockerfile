# The command package is intentionally an argument: the composition root owns
# wiring the concrete database/domain/Discord adapters to internal/httpadmin.
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG CMD_PACKAGE=./cmd/ddbm
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/ddbm ${CMD_PACKAGE}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ddbm /ddbm
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/ddbm"]
