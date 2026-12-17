FROM mysql:8.4
COPY auth.sql characters.sql /seed/
COPY 10-load.sh /docker-entrypoint-initdb.d/
