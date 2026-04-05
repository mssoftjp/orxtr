#!/usr/bin/env bash
set -euo pipefail

topic=${NTFY_TOPIC:-}
if [[ -z "$topic" ]]; then
  echo "notify-ntfy.sh requires NTFY_TOPIC" >&2
  exit 1
fi

title=${ORXTR_NOTIFY_TITLE:-orxtr}
message=${ORXTR_NOTIFY_MESSAGE:-Notification}
priority=default
if [[ "${ORXTR_NOTIFY_KIND:-info}" == "action_required" ]]; then
  priority=high
fi

curl -fsS \
  -H "Title: ${title}" \
  -H "Priority: ${priority}" \
  -H "Tags: orxtr" \
  --data "${message}" \
  "https://ntfy.sh/${topic}" >/dev/null
