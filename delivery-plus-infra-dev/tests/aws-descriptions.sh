#!/usr/bin/env bash
# EC2 accepts only a-zA-Z0-9, spaces and ._-:/()#,@[]+=&;{}!$* in security group and rule descriptions,
# and it says so only at apply time: a plan, and so `terraform test`, passes. This reads every security
# group and rule in the Terraform code and fails on any other character (an apostrophe, a typographic
# quote, an arrow), so the mistake shows in CI instead of halfway through an apply.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"

python3 - "$root/terraform" <<'PY'
import pathlib, re, sys

types = ("aws_security_group", "aws_vpc_security_group_ingress_rule", "aws_vpc_security_group_egress_rule")
allowed = re.compile(r"^[A-Za-z0-9 ._\-:/()#,@\[\]+=&;{}!$*]*$")
block = re.compile(r'resource\s+"(%s)"\s+"([^"]+)"\s*{' % "|".join(types))
problems, checked = [], 0

for path in sorted(pathlib.Path(sys.argv[1]).rglob("*.tf")):
    if ".terraform" in path.parts:
        continue
    text = path.read_text()
    for match in block.finditer(text):
        depth, i = 1, match.end()
        while depth and i < len(text):
            depth += {"{": 1, "}": -1}.get(text[i], 0)
            i += 1
        for desc in re.findall(r'^\s*description\s*=\s*"((?:[^"\\]|\\.)*)"', text[match.end():i], re.M):
            checked += 1
            literal = re.sub(r"\$\{[^}]*\}", "x", desc)  # interpolations are checked where their values are set
            if not allowed.match(literal):
                bad = sorted(set(c for c in literal if not allowed.match(c)))
                line = text.count("\n", 0, match.start()) + 1
                problems.append(f"{path.relative_to(sys.argv[1])}:{line} {match.group(1)}.{match.group(2)}: {bad!r} in {desc!r}")

if checked == 0:
    sys.exit("No security group descriptions found: the test no longer reads the code.")
for p in problems:
    print("EC2 rejects", p)
if problems:
    sys.exit(1)
print(f"{checked} security group descriptions use only characters EC2 accepts")
PY
