#!/bin/sh
# Runs once, on the database's first start (when the dbdata volume is empty).
# If docker/seed/seed.sql exists, load it (a full dump: tables + data).
# Creating or updating the tables is up to the API, which runs migrations/ when it starts.
set -e

if [ -f /seed/seed.sql ]; then
  echo "init.sh: loading /seed/seed.sql"
  MYSQL_PWD="$MARIADB_ROOT_PASSWORD" mariadb --protocol=socket -uroot "$MARIADB_DATABASE" < /seed/seed.sql
else
  echo "init.sh: no seed found, the API will create empty tables"
fi
