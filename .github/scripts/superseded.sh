#!/usr/bin/env bash
# Prints a later commit of the branch that makes this run's job unnecessary, or
# nothing: for publish, one that published or still may; for deploy, one deployed.
#
#   superseded.sh publish|deploy
#
# Reads GH_TOKEN, GITHUB_REPOSITORY, GITHUB_SHA and GITHUB_REF_NAME.
set -euo pipefail

case "${1:-}" in
  publish)
    # The build step, not the job: a publish that stepped aside succeeds too.
    match='.name == "Publish" and (.status != "completed" or
      any(.steps[]; .name == "Build and publish image" and .conclusion == "success"))'
    ;;
  deploy) match='.name == "Deploy" and .conclusion == "success"' ;;
  *)
    echo "superseded.sh: want publish or deploy, got '${1:-}'" >&2
    exit 2
    ;;
esac

repo="repos/${GITHUB_REPOSITORY}"
later="$(gh api --paginate \
  "${repo}/compare/${GITHUB_SHA}...${GITHUB_REF_NAME}?per_page=100" --jq '.commits[].sha')"

for sha in ${later}; do
  runs="$(gh api "${repo}/actions/workflows/ci.yml/runs?event=push&head_sha=${sha}" \
    --jq '.workflow_runs[].id')"
  for run in ${runs}; do
    found="$(gh api "${repo}/actions/runs/${run}/jobs?per_page=100" \
      --jq "any(.jobs[]; ${match})")"
    if [[ "${found}" == "true" ]]; then
      echo "${sha}"
      exit 0
    fi
  done
done
