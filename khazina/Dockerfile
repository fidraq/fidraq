FROM golang:1.27.5 AS base
WORKDIR /khazina
COPY go.mod go.sum ./
RUN go mod download
COPY . .


FROM base AS builder
RUN CGO_ENABLED=0 GOOS=linux go build -o /main main.go


FROM alpine:3.24.4 AS certs
RUN apk --update add ca-certificates


FROM scratch
ENV ADMIN_ADDR=:9464
COPY --from=builder /main /main
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
CMD [ "/main" ]
