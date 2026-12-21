#!/bin/sh
# First start only (empty volume): the app gets its own role, owner of its
# database but not a superuser, so a compromised app cannot read server files
# or run programs through COPY ... PROGRAM. POSTGRES_USER stays for admin work.
set -eu
psql -v ON_ERROR_STOP=1 -v pw="$WK_DB_PASSWORD" --username "$POSTGRES_USER" --dbname postgres <<'SQL'
CREATE ROLE watchkeeper LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD :'pw';
CREATE DATABASE watchkeeper OWNER watchkeeper;
SQL
