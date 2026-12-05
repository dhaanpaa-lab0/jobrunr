#!/usr/bin/env bash
# shellcheck disable=SC2016
D="$(pwd)"
osascript -e "tell application \"Terminal\" to do script \"cd '$D' && air\""
osascript -e "tell application \"Terminal\" to do script \"cd '$D/web' && npm run dev\""
