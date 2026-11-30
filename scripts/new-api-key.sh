#!/usr/bin/env bash
# new-api-key.sh NAME VAULT ITEM — make a scoped Herald API key that nobody has to see.
#
# Generates a random token, saves it in a new 1Password item VAULT/ITEM (field "password",
# so the app reads it as op://VAULT/ITEM/password) with the 1Password CLI, and prints only
# the entry to add to Herald's keys file, which holds the token's SHA-256, not the token.
# Run it yourself; 1Password asks you to approve the write.
set -euo pipefail
[ $# -eq 3 ] || { echo "usage: $0 NAME VAULT ITEM   e.g. $0 grocassist HomeLab grocassist-herald-key" >&2; exit 2; }
name=$1 vault=$2 item=$3
[[ $name =~ ^[a-z0-9][a-z0-9_-]*$ ]] || { echo "NAME: lower case letters, digits, _ or -" >&2; exit 2; }
command -v op >/dev/null || { echo "needs the 1Password CLI (op)" >&2; exit 1; }
if op item get "$item" --vault "$vault" >/dev/null 2>&1; then
    echo "$vault/$item already exists; pick another ITEM (or delete it first)" >&2; exit 1
fi

token=$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=\n')
hash=$(printf %s "$token" | { sha256sum 2>/dev/null || shasum -a 256; } | cut -d' ' -f1)
# The template goes in on stdin, so the token never appears in a command line or on screen
printf '{"title":%s,"category":"PASSWORD","fields":[{"id":"password","type":"CONCEALED","purpose":"PASSWORD","label":"password","value":"%s"}]}' \
    "$(printf %s "$item" | jq -Rs .)" "$token" | op item create --vault "$vault" >/dev/null
unset token

cat <<OUT
Saved the token as op://$vault/$item/password.
Add this to Herald's keys file (HERALD_KEYS_FILE) and redeploy Herald:

  - name: $name
    token_sha256: $hash
    allow_refs: ["op://VAULT/ITEM/field"]   # what $name may read
    can: [materialize]
OUT
