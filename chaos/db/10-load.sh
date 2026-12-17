#!/bin/bash
# Throwaway databases: the schema only, no accounts or characters.
set -euo pipefail
export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"
for db in auth characters; do
  mysql -uroot -e "CREATE DATABASE $db DEFAULT CHARACTER SET utf8mb4; GRANT ALL ON $db.* TO '$MYSQL_USER'@'%'"
  mysql -uroot "$db" < "/seed/$db.sql"
done
