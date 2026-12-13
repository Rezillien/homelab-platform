# shellcheck shell=sh
# The fetch-model init container (templates/deployment.yaml): make sure
# $MODELS_DIR holds the model $FILE with checksum $SHA256, downloading it
# from $URL if needed. Run with `sh -ec`.
cd "${MODELS_DIR:-/models}" || exit 1
mkdir -p cuda-cache
if [ -f "$FILE" ] && [ "$(cat "$FILE.sha256" 2>/dev/null)" = "$SHA256" ]; then
  echo "model $FILE present"; exit 0
fi
# Partial downloads of other models go; complete models stay.
find . -mindepth 1 -maxdepth 1 -name '*.part' ! -name "$FILE.part" -exec rm -f {} +
echo "downloading $FILE"
curl -fsSL --retry 5 --retry-all-errors -C - -o "$FILE.part" "$URL"
# A bad file goes, or the next start would try to resume it.
echo "$SHA256  $FILE.part" | sha256sum -c - || { rm -f "$FILE.part"; exit 1; }
mv "$FILE.part" "$FILE"
echo "$SHA256" > "$FILE.sha256"
# Only now, with the new model verified: one model per volume.
find . -mindepth 1 -maxdepth 1 ! -name "$FILE" ! -name "$FILE.sha256" ! -name cuda-cache ! -name lost+found -exec rm -rf {} +
