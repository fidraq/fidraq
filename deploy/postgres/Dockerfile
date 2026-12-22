FROM postgres:19.0
RUN apt-get update \
 && apt-get install -y --no-install-recommends barman-cli-cloud=3.21.0-1.pgdg13+1 python3-boto3=1.37.9-1 python3-zstandard=0.23.0-4 \
 && rm -rf /var/lib/apt/lists/* \
 && install -d -o postgres -g postgres -m 700 /backups
ENV AWS_REQUEST_CHECKSUM_CALCULATION=when_required \
    AWS_RESPONSE_CHECKSUM_VALIDATION=when_required
COPY --chmod=755 bin/ /usr/local/bin/
COPY initdb/ /docker-entrypoint-initdb.d/
ENTRYPOINT ["fidraq-postgres"]
CMD ["postgres"]
