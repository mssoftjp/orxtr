#!/usr/bin/env bash
set -euo pipefail

title=${ORXTR_NOTIFY_TITLE:-orxtr}
message=${ORXTR_NOTIFY_MESSAGE:-Notification}
kind=${ORXTR_NOTIFY_KIND:-info}

escape_applescript() {
  local value=${1//\\/\\\\}
  value=${value//\"/\\\"}
  printf '%s' "$value"
}

sound_clause=""
if [[ "$kind" == "action_required" ]]; then
  sound_clause=' sound name "Submarine"'
fi

osascript -e "display notification \"$(escape_applescript "$message")\" with title \"$(escape_applescript "$title")\"${sound_clause}"
