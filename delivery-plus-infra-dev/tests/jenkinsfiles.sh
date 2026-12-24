#!/usr/bin/env bash
# Pipeline code runs in Jenkins' script sandbox, which rejects some Groovy only when the build reaches it
# (RejectedAccessException), long after the pipeline has started. This fails on the forms that the
# sandbox is known to reject, so they show up in CI instead of in the middle of a deploy.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
status=0
files=("$root"/jenkins/pipelines/*.Jenkinsfile)
[ -e "${files[0]}" ] || { echo "No Jenkinsfiles found: the test no longer reads the pipelines." >&2; exit 1; }

# env[key] = value goes through DefaultGroovyMethods.putAt, which the sandbox rejects: assign env.NAME instead.
if grep -nE '\benv\[[^]]+\]\s*=' "${files[@]}"; then
  echo "Dynamic env[...] assignment: the Jenkins sandbox rejects it. Assign env.NAME = value instead." >&2
  status=1
fi

[ "$status" -eq 0 ] && echo "${#files[@]} Jenkinsfiles use no sandbox-rejected forms"
exit "$status"
