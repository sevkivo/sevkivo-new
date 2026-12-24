#!/usr/bin/env bash
# Delete everything the dev setup created in AWS, so nothing is billed: the dev stack (app host,
# buckets), the platform stack (network, ECR, Jenkins host) and the Terraform state bucket.
# scripts/dev-up.sh brings it all back. Run from the root of delivery-plus-infra:
#
#   export AWS_PROFILE=<your admin profile>
#   scripts/dev-down.sh                       # asks you to type "destroy" first
#   scripts/dev-down.sh --keep-state-bucket   # keep the (almost free) state bucket
#
# It keeps the deploy key (~/.ssh/delivery-plus-deploy) so dev-up.sh reuses it. Everything on the
# hosts (Jenkins history, the dev database, uploaded files, images in ECR) is gone for good.
set -euo pipefail

REGION="${REGION:-${AWS_REGION:-eu-central-1}}"
PROJECT="delivery-plus"
KEEP_BUCKET=false
[[ "${1:-}" == "--keep-state-bucket" ]] && KEEP_BUCKET=true

[[ -f Makefile && -d terraform/bootstrap ]] || { echo "Run this from the root of delivery-plus-infra." >&2; exit 1; }
for tool in terraform aws python3; do
  command -v "$tool" >/dev/null || { echo "Missing: $tool" >&2; exit 1; }
done
export AWS_REGION="$REGION" AWS_DEFAULT_REGION="$REGION"

ACCOUNT="$(aws sts get-caller-identity --query Account --output text)"
BUCKET="${PROJECT}-tfstate-${ACCOUNT}"
echo "Account $ACCOUNT, region $REGION, state bucket $BUCKET"
echo "This deletes the Delivery Plus dev environment, Jenkins and all their data."
read -r -p 'Type "destroy" to go on: ' answer
[[ "$answer" == "destroy" ]] || { echo "Nothing deleted."; exit 1; }

state_exists() {
  aws s3api head-object --bucket "$BUCKET" --key "$1/terraform.tfstate" >/dev/null 2>&1
}

if aws s3api head-bucket --bucket "$BUCKET" 2>/dev/null; then
  echo "== 1. Dev stack (app host, app buckets)"
  if state_exists dev; then
    STATE_BUCKET="$BUCKET" scripts/tf-init.sh dev >/dev/null
    terraform -chdir=terraform/stacks/dev destroy -auto-approve -input=false \
      -var "state_bucket=$BUCKET" -var "region=$REGION"
  else
    echo "Not created, skipping."
  fi

  echo "== 2. Platform stack (network, ECR, Jenkins host)"
  if state_exists platform; then
    P=terraform/stacks/platform
    STATE_BUCKET="$BUCKET" scripts/tf-init.sh platform >/dev/null
    JENKINS_IP="$(terraform -chdir="$P" output -raw jenkins_public_ip 2>/dev/null || true)"
    # Destroy only needs the variables to be valid; their values don't matter.
    key_pub="$HOME/.ssh/delivery-plus-deploy.pub"
    if [[ -f "$P/terraform.tfvars" ]]; then
      var_args=()
    else
      [[ -f "$key_pub" ]] || { echo "Need $P/terraform.tfvars or $key_pub." >&2; exit 1; }
      var_args=(-var "admin_cidrs=[\"127.0.0.1/32\"]" -var "ssh_public_key=$(cat "$key_pub")")
    fi
    terraform -chdir="$P" destroy -auto-approve -input=false \
      -var "state_bucket=$BUCKET" -var "region=$REGION" ${var_args[@]+"${var_args[@]}"}
    if [[ -n "$JENKINS_IP" ]]; then ssh-keygen -R "$JENKINS_IP" >/dev/null 2>&1 || true; fi
  else
    echo "Not created, skipping."
  fi

  if [[ "$KEEP_BUCKET" == true ]]; then
    echo "== 3. State bucket kept: $BUCKET"
  else
    echo "== 3. State bucket (every version, then the bucket)"
    python3 - "$BUCKET" "$REGION" <<'PY'
import sys, boto3
bucket = boto3.resource("s3", region_name=sys.argv[2]).Bucket(sys.argv[1])
bucket.object_versions.delete()
bucket.delete()
PY
    rm -f terraform/bootstrap/terraform.tfstate terraform/bootstrap/terraform.tfstate.backup
    echo "Deleted $BUCKET"
  fi
else
  echo "No state bucket $BUCKET: nothing was created in this account, or it is already gone."
fi

rm -rf terraform/stacks/dev/.terraform terraform/stacks/platform/.terraform

echo "== Anything still tagged Project=$PROJECT in $REGION"
left="$(aws resourcegroupstaggingapi get-resources --tag-filters "Key=Project,Values=$PROJECT" \
  --query 'ResourceTagMappingList[].ResourceARN' --output text)"
if [[ -z "$left" || "$left" == "None" ]]; then
  echo "None. Nothing left to bill."
else
  echo "$left" | tr '\t' '\n'
  echo "(Just-deleted resources can show here for a few minutes. Run it again later to be sure.)"
fi
echo "Bring it back with: scripts/dev-up.sh"
