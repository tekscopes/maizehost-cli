#!/bin/sh
# Checks that the customer-facing files (the GitHub Action, the CI templates and the docs) never name the cloud
# provider behind MaizeHost, its services or its identifiers. Exits 1, listing the lines, when one does.
#
#   sh cli/docs/check-words.sh
#
# Run from anywhere: the paths are taken from this script's own folder.

set -u

here="$(cd "$(dirname "$0")" && pwd)"
cli="$(cd "$here/.." && pwd)"
self="$here/$(basename "$0")"

# Whole words, any case. Built from pieces so this file doesn't contain the words it looks for.
words="a""ws|ama""zon|ama""zonaws|lam""bda|s""3|cloud""watch|cloud""front|cloud""formation|a""rn|event""bridge|far""gate|e""cs|e""c2|i""am|s""ts|s""sm|dynamo""db|api""gw|execute""-api|bo""to3|boto""core"

# Provider identifiers: runtime ids with their suffixes, region codes, and the provider's header prefix.
ids="nodejs[0-9]+\\.x|provided\\.al2(023)?|java[0-9]+\\.al2|\\b(us|eu|ap|af|ca|me|sa|il|mx)-(north|south|east|west|central|northeast|southeast|northwest|southwest)-[0-9]\\b|x-a""mz"

found=0
for dir in "$cli/action" "$cli/templates" "$cli/docs"; do
  [ -d "$dir" ] || continue
  hits="$(grep -rniwE "$words" "$dir" 2>/dev/null | grep -v "^$self:")"
  if [ -n "$hits" ]; then
    printf '%s\n' "$hits"
    found=1
  fi
  hits="$(grep -rniE "$ids" "$dir" 2>/dev/null | grep -v "^$self:")"
  if [ -n "$hits" ]; then
    printf '%s\n' "$hits"
    found=1
  fi
done

if [ "$found" -ne 0 ]; then
  echo "check-words: the lines above name the provider or its identifiers. Use our own words instead." >&2
  exit 1
fi
echo "check-words: ok, no provider words in cli/action, cli/templates or cli/docs."
