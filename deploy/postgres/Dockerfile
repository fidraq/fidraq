FROM golang:1.27.5 AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /fidraq-postgres .


FROM postgres:19.0
RUN apt-get update \
 && apt-get install -y --no-install-recommends barman-cli-cloud=3.20.1-1.pgdg13+1 python3-barman=3.20.1-1.pgdg13+1 python3-boto3=1.37.9-1 python3-zstandard=0.23.0-4 \
 && rm -rf /var/lib/apt/lists/* \
 && install -d -o postgres -g postgres -m 700 /backups
ENV AWS_REQUEST_CHECKSUM_CALCULATION=when_required \
    AWS_RESPONSE_CHECKSUM_VALIDATION=when_required
COPY --from=builder /fidraq-postgres /usr/local/bin/fidraq-postgres
COPY initdb/ /docker-entrypoint-initdb.d/
ENTRYPOINT ["fidraq-postgres", "run"]
CMD ["postgres"]
