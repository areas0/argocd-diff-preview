#!/bin/sh
# Sourced (not executed) by nginx's /docker-entrypoint.sh because of the .envsh suffix, so the
# export reaches the envsubst step. A SAS pasted from Vault may start with "?"; the template adds its own.
ARGODIFF_READ_SAS="${ARGODIFF_READ_SAS#\?}"
export ARGODIFF_READ_SAS
