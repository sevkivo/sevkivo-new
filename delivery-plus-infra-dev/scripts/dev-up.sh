#!/usr/bin/env bash
# Build the dev setup from nothing up to a running Jenkins (steps 1 to 4 of docs/bootstrap.md):
# deploy key, state bucket, platform stack, Jenkins. It is safe to run again; what exists is kept.
# scripts/dev-down.sh removes it all. Run from the root of delivery-plus-infra:
#
#   export AWS_PROFILE=<your admin profile>
#   scripts/dev-up.sh
#
# Needs terraform >= 1.10, ssh, curl, and `pip install -r ci/requirements.txt` (Ansible, boto3,
# the AWS CLI). Then continue in Jenkins: dev-terraform, dev-ansible, dev-deploy (steps 5 to 7).
set -euo pipefail

REGION="${REGION:-${AWS_REGION:-eu-central-1}}"
PROJECT="delivery-plus"
KEY="$HOME/.ssh/delivery-plus-deploy"
P=terraform/stacks/platform

[[ -f Makefile && -d terraform/bootstrap ]] || { echo "Run this from the root of delivery-plus-infra." >&2; exit 1; }
for tool in terraform ansible-playbook aws ssh ssh-keygen curl; do
  command -v "$tool" >/dev/null || { echo "Missing: $tool (see docs/bootstrap.md, 'Before you start')." >&2; exit 1; }
done
export AWS_REGION="$REGION" AWS_DEFAULT_REGION="$REGION"

ACCOUNT="$(aws sts get-caller-identity --query Account --output text)"
BUCKET="${PROJECT}-tfstate-${ACCOUNT}"
echo "Account $ACCOUNT, region $REGION"
echo "This creates the network, ECR and the Jenkins host (about \$45 a month while it runs)."
read -r -p "Go on? [y/N] " ok
[[ "$ok" == "y" ]] || exit 1

echo "== 1. Deploy key"
if [[ -f "$KEY" ]]; then echo "Using $KEY"; else ssh-keygen -t ed25519 -f "$KEY" -C delivery-plus-deploy -N ''; fi

echo "== 2. State bucket"
terraform -chdir=terraform/bootstrap init -input=false >/dev/null
if [[ ! -f terraform/bootstrap/terraform.tfstate ]] && aws s3api head-bucket --bucket "$BUCKET" 2>/dev/null; then
  echo "The bucket exists without local state (kept by dev-down.sh, or another machine): importing it."
  terraform -chdir=terraform/bootstrap import -input=false -var "region=$REGION" aws_s3_bucket.state "$BUCKET"
fi
terraform -chdir=terraform/bootstrap apply -auto-approve -input=false -var "region=$REGION"

echo "== 3. Platform stack (network, ECR, Jenkins host)"
MY_IP="$(curl -fsS https://checkip.amazonaws.com | tr -d '[:space:]')"
echo "Jenkins will accept your current IP only: $MY_IP"
cat > "$P/terraform.tfvars" <<EOF
region                = "$REGION"
state_bucket          = "$BUCKET"
admin_cidrs           = ["$MY_IP/32"]
ssh_public_key        = "$(cat "$KEY.pub")"
jenkins_instance_type = "t3.medium"
EOF
STATE_BUCKET="$BUCKET" scripts/tf-init.sh platform >/dev/null
terraform -chdir="$P" apply -auto-approve -input=false
JENKINS_IP="$(terraform -chdir="$P" output -raw jenkins_public_ip)"

echo "== 4. Jenkins on $JENKINS_IP (waiting for SSH)"
ssh-keygen -R "$JENKINS_IP" >/dev/null 2>&1 || true
for _ in $(seq 1 30); do
  ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o ConnectTimeout=5 -i "$KEY" "ubuntu@$JENKINS_IP" true 2>/dev/null && break
  sleep 10
done
(cd ansible && DEPLOY_KEY_FILE="$KEY" ansible-playbook playbooks/jenkins.yml --private-key "$KEY")

PASSWORD="$(ssh -i "$KEY" "ubuntu@$JENKINS_IP" sudo cat /opt/jenkins/secrets/JENKINS_ADMIN_PASSWORD)"
cat <<EOF

Jenkins is up.
  URL:      https://jenkins.${JENKINS_IP//./-}.sslip.io/
  User:     admin
  Password: $PASSWORD

Next, in Jenkins (docs/bootstrap.md, steps 5 to 7):
  5. dev-terraform  ACTION=apply  -> review tfplan.txt, approve
  6. dev-ansible    CHECK_MODE on, then off
  7. dev-deploy     BACKEND_REF=dev, SEED_DEMO on   (about 25 minutes the first time)

Done for the day? scripts/dev-down.sh deletes it all; dev-up.sh brings it back.
EOF
