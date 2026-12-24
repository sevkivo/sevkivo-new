#!/usr/bin/env bash
# The dynamic inventory's `compose` block (ansible/inventories/dev/aws_ec2.yml), rendered by Ansible's own
# constructed plugin against a fake EC2 host, so it runs without AWS. Inventory plugins skip a failing
# expression silently (`strict: false`), and an unset ansible_host makes SSH try the Name tag as a hostname:
# this checks the address an admin workstation and Jenkins each get.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cat > "${work}/hosts.yml" <<'YAML'
all:
  hosts:
    delivery-plus-jenkins:
      public_ip_address: 203.0.113.10
      private_ip_address: 10.40.1.113
YAML

# The real compose block and use_extra_vars, under the constructed plugin.
python3 - "${root}/ansible/inventories/dev/aws_ec2.yml" "${work}/zz.constructed.yml" <<'PY'
import sys, yaml
source = yaml.safe_load(open(sys.argv[1]))
config = {
    "plugin": "ansible.builtin.constructed",
    "strict": True,
    "use_extra_vars": source.get("use_extra_vars", False),
    "compose": {"ansible_host": source["compose"]["ansible_host"]},
}
yaml.safe_dump(config, open(sys.argv[2], "w"))
PY

host_for() {
  ANSIBLE_INVENTORY_ENABLED=ansible.builtin.yaml,ansible.builtin.constructed \
    ansible-inventory -i "${work}/hosts.yml" -i "${work}/zz.constructed.yml" "$@" --host delivery-plus-jenkins \
    | python3 -c 'import json, sys; print(json.load(sys.stdin).get("ansible_host", "(not set)"))'
}

fail=0
check() {
  if [[ "$2" == "$3" ]]; then echo "  ok: $1 -> $2"; else echo "  FAIL: $1 -> $2 (expected $3)"; fail=1; fi
}

echo "Inventory: ansible_host"
check "admin workstation" "$(host_for)" "203.0.113.10"
check "Jenkins (-e private_network=true)" "$(host_for -e private_network=true)" "10.40.1.113"
exit "$fail"
