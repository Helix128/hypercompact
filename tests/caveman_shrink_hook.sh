#!/bin/sh
# Record whether Caveman offered a rewrite without modifying its hook response.
set -eu
export CAVEMAN_NATIVE_MODE=safe
result=$(caveman shrink-hook)
case "$result" in
  *'"updatedInput"'*) printf '%s\n' replacement >> caveman-evidence ;;
esac
printf '%s' "$result"
