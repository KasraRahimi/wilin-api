#!/bin/sh
# Runs once, on the database's first start (when the dbdata volume is empty).
# If docker/seed/seed.sql exists, load it (a full dump: tables + data).
# Otherwise create empty tables from the sqlc schema files.
set -e

run_sql() {
  MYSQL_PWD="$MARIADB_ROOT_PASSWORD" mariadb --protocol=socket -uroot "$MARIADB_DATABASE" < "$1"
}

if [ -f /seed/seed.sql ]; then
  echo "init.sh: loading /seed/seed.sql"
  run_sql /seed/seed.sql
else
  echo "init.sh: no seed found, creating empty schema"
  for table in users proposal recovery kalan; do
    run_sql "/schema/$table/schema.sql"
  done
fi
