#!/usr/bin/env bash
# Runs the headless smoke test and fails on engine script errors, which do
# not stop the GDScript harness on their own.
set -u
cd "$(dirname "$0")/.."

out=$(godot --headless --path . res://tools/smoke_test.tscn 2>&1)
code=$?
echo "$out"

if [ "$code" -ne 0 ]; then
    exit "$code"
fi
if echo "$out" | grep -Eq "SCRIPT ERROR|Parse Error|Invalid call|Invalid access"; then
    echo "SMOKE TEST FAIL: script errors in output"
    exit 1
fi
echo "SMOKE TEST PASS (no script errors)"
