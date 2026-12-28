#!/usr/bin/env bash
# Pre-publication hygiene audit.
#
# Checks for the things that must never reach a public repo: private network
# addresses, credentials, and absolute paths that only exist on the author's machine.
# It is deliberately simple and greppable so a reviewer can see exactly what it does.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
cd "$Z" || exit 1

# golang-* directories are fetched third-party skills (gitignored), not project source.
EXCL="--exclude-dir=opentelemetry-demo --exclude-dir=.git --exclude-dir=bin --exclude-dir=out --exclude-dir=golang-*"
fail=0

echo "=== 1. private network addresses ==="
hits=$(grep -rnE '192\.168\.[0-9]+\.[0-9]+' $EXCL . 2>/dev/null | head -20)
if [ -n "$hits" ]; then echo "$hits"; fail=1; else echo "  clean"; fi

echo
echo "=== 2. credentials in source ==="
hits=$(grep -rniE '(api[_-]?key|secret|passwd|password|token)[[:space:]]*[:=][[:space:]]*"[A-Za-z0-9_/+-]{16,}"' $EXCL . 2>/dev/null | head -20)
if [ -n "$hits" ]; then echo "$hits"; fail=1; else echo "  clean"; fi

echo
echo "=== 3. hardcoded author-machine absolute paths ==="
# The audit script itself contains the pattern strings, so exclude it from its own scan.
hits=$(grep -rnE '/srv/hermes|/Users/[A-Za-z0-9._-]+' $EXCL --exclude=hygiene.sh . 2>/dev/null | head -20)
if [ -n "$hits" ]; then echo "$hits"; fail=1; else echo "  clean"; fi

echo
echo "=== 4. licence files present ==="
for f in LICENSE NOTICE; do
  if [ -f "$f" ]; then echo "  $f present"; else echo "  MISSING: $f"; fail=1; fi
done

echo
echo "=== 5. no vendored competitor source ==="
hits=$(grep -rn 'boracomet/go-anything' --include='*.go' $EXCL . 2>/dev/null | head -5)
if [ -n "$hits" ]; then echo "  imports go-anything: $hits"; fail=1; else echo "  clean"; fi

echo
if [ $fail -eq 0 ]; then echo "HYGIENE: PASS"; else echo "HYGIENE: ISSUES FOUND"; fi
exit $fail
