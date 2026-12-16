#!/usr/bin/env bash
# Builds the three images from $SRC into the registry under $TAG.
set -uo pipefail
source "$(dirname "$0")/env.sh"
az account set -s "$SUB"
: "${TAG:?set TAG to a new image tag}"
IMAGES=(hub-agent member-agent bugbash-fulfiller)
for i in "${IMAGES[@]}"; do   # a reused tag would not restart the pods, and would hide a failed build
  az acr repository show-tags -n "$ACR" --repository "$i" -o tsv 2>/dev/null | grep -qx "$TAG" && { echo "tag $TAG exists already: pick a new one"; exit 1; }
done
CTX=$(mktemp -d); (cd "$SRC" && cp -R go.mod go.sum apis pkg cmd hack "$CTX/"); rm -rf "$CTX/hack/tools" "$CTX/hack/bugbash-fulfiller/"{out,env.local.sh}; cd "$CTX"
for i in hub-agent member-agent; do
  az acr build -r "$ACR" -t "${i}:${TAG}" -f "hack/bugbash-fulfiller/${i}.Dockerfile" --platform linux/amd64 \
    --build-arg TARGETOS=linux --build-arg TARGETARCH=amd64 --build-arg BUILDARCH=amd64 . >"$BB/out/build-${i}-${TAG}.log" 2>&1 &
done
az acr build -r "$ACR" -t "bugbash-fulfiller:${TAG}" -f hack/bugbash-fulfiller/Dockerfile --platform linux/amd64 . >"$BB/out/build-bugbash-fulfiller-${TAG}.log" 2>&1 &
wait; rm -rf "$CTX"
rc=0; for i in "${IMAGES[@]}"; do az acr repository show-tags -n "$ACR" --repository "$i" -o tsv 2>/dev/null | grep -qx "$TAG" || { echo "IMAGE MISSING ${i}"; tail -5 "$BB/out/build-${i}-${TAG}.log"; rc=1; }; done
exit $rc
