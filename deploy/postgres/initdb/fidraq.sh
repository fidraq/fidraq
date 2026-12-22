psql -v ON_ERROR_STOP=1 -U postgres -d postgres -v password="$DB_PASSWORD" <<'SQL'
CREATE ROLE fidraq LOGIN PASSWORD :'password';
CREATE DATABASE fidraq OWNER fidraq;
SQL
