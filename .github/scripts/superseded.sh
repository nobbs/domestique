#!/usr/bin/env bash
# Names a later commit of the branch that makes this run's <job> unnecessary, or
# prints nothing. "succeeded": that commit's job succeeded; "coming": or still may.
#
#   superseded.sh <job name> succeeded|coming
#
# Reads GH_TOKEN, GITHUB_REPOSITORY, GITHUB_SHA and GITHUB_REF_NAME.
set -euo pipefail

job="$1"
case "$2" in
  succeeded) match='.conclusion == "success"' ;;
  coming) match='.conclusion == "success" or .status != "completed"' ;;
  *)
    echo "superseded.sh: want succeeded or coming, got '$2'" >&2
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
      --jq "any(.jobs[]; .name == \"${job}\" and (${match}))")"
    if [[ "${found}" == "true" ]]; then
      echo "${sha}"
      exit 0
    fi
  done
done
