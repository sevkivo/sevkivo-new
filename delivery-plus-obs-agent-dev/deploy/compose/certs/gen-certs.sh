#!/bin/sh
# Generates a DEVELOPMENT CA, a collector server certificate, an agent client
# certificate (mTLS) and an ingest bearer token. Do not use these in production:
# keys are made world-readable so the non-root collector container can read them.
set -eu
cd "$(dirname "$0")"
[ -f ca.crt ] && { echo "certs already exist (delete ca.* server.* agent.* ingest_token to regenerate)"; exit 0; }

openssl req -x509 -newkey rsa:3072 -nodes -days 365 -subj "/CN=delivery-plus-obs-dev-ca" \
  -keyout ca.key -out ca.crt

openssl req -newkey rsa:3072 -nodes -subj "/CN=otel-collector" -keyout server.key -out server.csr
printf 'subjectAltName=DNS:otel-collector,DNS:localhost\nextendedKeyUsage=serverAuth\n' > server.ext
openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 365 -extfile server.ext -out server.crt

openssl req -newkey rsa:3072 -nodes -subj "/CN=obs-agent" -keyout agent.key -out agent.csr
printf 'extendedKeyUsage=clientAuth\n' > agent.ext
openssl x509 -req -in agent.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 365 -extfile agent.ext -out agent.crt

openssl rand -hex 32 | tr -d '\n' > ingest_token
rm -f server.csr agent.csr server.ext agent.ext ca.srl
chmod 644 *.key *.crt ingest_token
echo "created CA, server and agent certificates, and ingest_token in $(pwd)"
