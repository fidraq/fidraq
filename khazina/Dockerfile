FROM golang:1.27.4 AS base
WORKDIR /src
COPY gen/go/go.mod gen/go/go.sum gen/go/
COPY khazina/go.mod khazina/go.sum khazina/
WORKDIR /src/khazina
RUN go mod download
WORKDIR /src
COPY gen/go gen/go
COPY khazina khazina


FROM base AS builder
WORKDIR /src/khazina
RUN CGO_ENABLED=0 GOOS=linux go build -o /main main.go


FROM alpine:3.24.4 AS certs
RUN apk --update add ca-certificates


FROM scratch
COPY --from=builder /main /main
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
CMD [ "/main" ]
