#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

PIPER_BIN="${PIPER_BIN:-piper}"
PIPER_DATA="${PIPER_DATA:-/opt/piper/espeak-ng-data}"
PIPER_MODEL="${PIPER_MODEL:-/opt/piper/models/en_US-lessac-low.onnx}"

if ! command -v "$PIPER_BIN" >/dev/null 2>&1; then
  echo "Piper is required to regenerate the robot prompt." >&2
  echo "Set PIPER_BIN, PIPER_DATA, and PIPER_MODEL, or run this inside the Vani image." >&2
  exit 1
fi
if [ ! -f "$PIPER_MODEL" ]; then
  echo "Piper model not found: $PIPER_MODEL" >&2
  exit 1
fi
if ! command -v ffmpeg >/dev/null 2>&1; then
  echo "ffmpeg is required to convert the prompt to 8 kHz mu-law." >&2
  exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

printf '%s\n' \
  "Hello. This is Vani. I am your robot assistant. The call is being recorded. Please say something after the tone." \
  | "$PIPER_BIN" --model "$PIPER_MODEL" --espeak_data "$PIPER_DATA" \
      --output_file "$tmp/robot.wav" --sentence_silence 0.15 --quiet

ffmpeg -y -loglevel error -i "$tmp/robot.wav" -ar 8000 -ac 1 -f mulaw "$tmp/robot.ulaw"
ffmpeg -y -loglevel error -f lavfi -i "sine=frequency=1000:duration=0.35" -ar 8000 -ac 1 -f mulaw "$tmp/beep.ulaw"

cat "$tmp/robot.ulaw" "$tmp/beep.ulaw" > robot.ulaw
echo "wrote $(pwd)/robot.ulaw"
