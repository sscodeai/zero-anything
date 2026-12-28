#!/usr/bin/env bash
# Fill the checkout skeleton by reasoning from the ORIGINAL service only.
#
# This is one "filler" step of the migration loop. It is deliberately a separate program
# from the judge so the two never share context:
#
#   this script  sees the original source + the skeleton + the last gate feedback
#   za-gate      sees only behaviour
#
# A green result therefore cannot be the filler pleasing the judge; it can only be the
# filler reproducing the original's observable behaviour.
#
# Two prompt rules matter, both learned the hard way:
#
#   1. The FILE is the deliverable. The agent must write code and answer with one line.
#      A prompt that says "emit the implementation as your answer" makes the model reason
#      until its output budget is exhausted and return nothing at all.
#   2. The answer must not be reachable. The previous go-zero implementation lives outside
#      the repo for comparison; telling the agent where it is would invalidate the test,
#      so the prompt names the original service and nothing else.
#
# Usage: fill-checkout.sh [feedback-file]
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
cd "$Z" || exit 1

# pi resolves apiKey: "$OPENCODE_GO_API_KEY" at runtime, and a non-interactive shell does
# not inherit it. Load an optional env file here; without this the run dies instantly with
# "No API key found for the selected model", which reads like a provider problem rather than a
# missing env. Set ZA_ENV_FILE to use a different file.
ENV_FILE="${ZA_ENV_FILE:-$Z/.env}"
if [ -z "${OPENCODE_GO_API_KEY:-}" ] && [ -f "$ENV_FILE" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
fi
if [ -z "${OPENCODE_GO_API_KEY:-}" ]; then
  echo "ABORT: OPENCODE_GO_API_KEY is not set and $ENV_FILE did not provide it"
  exit 2
fi

FEEDBACK="${1:-}"
TARGET="services/checkout/internal/logic"
ORIGINAL="opentelemetry-demo/src/checkout"
PROMPT_FILE="$Z/out/migrate/fill-prompt.txt"
mkdir -p "$Z/out/migrate"

cat > "$PROMPT_FILE" <<EOF
You are migrating the OpenTelemetry demo's checkout service to go-zero.

The go-zero SKELETON is at: $TARGET
Its business logic has been removed. Every method currently returns
"not implemented". Your job is to reconstruct that logic.

READ THIS FIRST — the authoritative source is the ORIGINAL service:
  $ORIGINAL/main.go          (the service being migrated)
  $ORIGINAL/money/money.go   (its money arithmetic)

Rules:

1. Read the original implementation and reproduce its OBSERVABLE BEHAVIOUR. Do not
   improve it. Known quirks that MUST be preserved:
     - a failed confirmation email is logged and ignored; the order still succeeds
     - the cart is cleared and the error from doing so is ignored
     - multiplication is repeated ADDITION (MultiplySlow), not units*qty
     - the shipping quote is requested in USD and converted afterwards, not before

2. Do NOT change these files:
     main.go, internal/svc/, internal/config/, etc/, gen/
   Only write inside $TARGET .
   main.go wires NewCheckout(svc); keep that constructor signature. Keep the embedded
   pb.UnimplementedCheckoutServiceServer in the struct.

3. THE MOST IMPORTANT RULE — EDIT, DO NOT REGENERATE.
   Do NOT overwrite a file that already contains an implementation. The bytes on disk are
   the result of previous work; replacing them wholesale destroys information, and when a
   gate failure is being reported it destroys the only thing that tells you what to change.

   First read every file in $TARGET. Then decide, per file:
     - file is still the skeleton (methods return errNotImplemented)?  -> write it
     - file has a real implementation?  -> use small targeted edits

   For a file with a real implementation, the ONLY acceptable operation is a substring
   replacement that changes the specific lines responsible for the reported behaviour.
   If you believe a wholesale rewrite is genuinely necessary, say so in your one-line
   answer and explain why — do not do it silently.

4. The FILE is the deliverable. Write the code with your file-editing tool, then reply
   with ONE line summarising what you wrote. Do NOT paste the implementation into your
   answer. A long verbatim answer will be truncated before you finish.

5. Make sure it compiles: run
     go build ./services/checkout/...
   from the repository root and fix any errors before you finish.
EOF

# The engineering brief is appended before any gate feedback, so explicit prompt
# rules and feedback retain precedence while generic standards are available.
if [ -f "$Z/docs/standards/FILLER-BRIEF.md" ]; then
  {
    printf '\n'
    cat "$Z/docs/standards/FILLER-BRIEF.md"
  } >> "$PROMPT_FILE"
fi

# The last gate failure, when present, is appended as structured feedback: which surface
# diverged and the two values. A bare "it failed" gives the agent nothing to act on.
if [ -n "$FEEDBACK" ] && [ -f "$FEEDBACK" ]; then
  cat >> "$PROMPT_FILE" <<EOF

5. A PREVIOUS ATTEMPT was compiled and deployed, and the behavioural gate REJECTED it.
   The gate compares the system's observable behaviour against a recording of the
   ORIGINAL service. Divergences from that attempt:

$(sed 's/^/     /' "$FEEDBACK")

   DIAGNOSE FIRST, THEN FIX MINIMALLY.
     a. Read the current $TARGET code as it stands NOW (the attempt that failed).
     b. Explain to yourself which line produces the recorded divergence, using the
        original source as the reference for what is correct.
     c. Edit ONLY what is wrong. Do not rewrite the file from scratch — a full rewrite
        throws away everything the previous attempt got right and makes the feedback
        useless.
     d. The gate does not tell you what the code should be; it tells you where the
        behaviour differs. The original source is the specification.
EOF
fi

echo "prompt: $PROMPT_FILE ($(wc -l < "$PROMPT_FILE") lines)"
echo "invoking pi ..."

# --print keeps it non-interactive; the run is bounded by a timeout because a stuck turn
# would otherwise block the loop forever with no output to diagnose.
cd "$Z" || exit 1
LOG="$Z/out/migrate/fill-$(date +%Y%m%d-%H%M%S).log"
timeout 1500 pi --print "$(cat "$PROMPT_FILE")" > "$LOG" 2>&1
rc=$?
echo "pi log: $LOG"

if [ $rc -eq 124 ]; then
  echo "filler timed out after 1500s"
  exit 2
fi
if [ $rc -ne 0 ]; then
  echo "filler exited $rc"
  exit $rc
fi

echo "filler finished"
