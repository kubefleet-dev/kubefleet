#!/usr/bin/env bash
# Creates the registry and the shard's AKS clusters (one hub, three members). Idempotent.
set -uo pipefail
rc=0
source "$(dirname "$0")/env.sh"
az account set -s "$SUB"
az group create -n "$RG_ACR" -l "$LOC" -o none
az acr show -n "$ACR" -o none 2>/dev/null || az acr create -g "$RG_ACR" -n "$ACR" -l "$LOC" --sku Standard -o none
az group create -n "$RG" -l "$LOC" -o none
# AKS_EXTRA_ARGS adds flags to every az aks create, for a subscription whose policy requires them
# (for example --kms-infrastructure-encryption Enabled). The bug bash itself needs none.
for c in "$HUB" "${MEMBERS[@]}"; do
  n=1; [[ $c == "$HUB" ]] && n=2
  az aks show -g "$RG" -n "$c" -o none 2>/dev/null || az aks create -g "$RG" -n "$c" -l "$LOC" --node-count $n \
    --node-vm-size "$VM" --generate-ssh-keys --enable-aad ${AKS_EXTRA_ARGS:-} --no-wait -o none || { echo "CREATE FAILED $c"; rc=1; }
done
az aks list -g "$RG" --query "[].{n:name,s:provisioningState}" -o tsv
exit $rc
