#!/usr/bin/env bash
set -euo pipefail
: "${TAG:?}" "${IMAGE:?}" "${GITHUB_REPOSITORY:?}" "${RUNNER_TEMP:?}"

version="$IMAGE:${TAG#v}"
gh release create "$TAG" --draft --verify-tag --title "$TAG" --generate-notes
docker buildx build --platform linux/amd64,linux/arm64,linux/arm/v7 \
  --label "org.opencontainers.image.source=https://github.com/$GITHUB_REPOSITORY" \
  --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
  --label "org.opencontainers.image.version=${TAG#v}" \
  --output "type=image,name=$IMAGE,push-by-digest=true,push=true" \
  --metadata-file "$RUNNER_TEMP/image.json" .
digest=$(jq -er '."containerimage.digest" | select(test("^sha256:[0-9a-f]{64}$"))' "$RUNNER_TEMP/image.json")
ref="$IMAGE@$digest"
docker buildx imagetools inspect "$ref" --raw | jq -e '
  [.manifests[].platform | select(.os=="linux") |
    if .architecture=="arm" then "arm/"+.variant else .architecture end]
  | sort == ["amd64","arm/v7","arm64"]'
# Only a missing manifest allows a new version. Fail closed on auth/network errors.
if result=$(docker buildx imagetools inspect "$version" 2>&1); then
  echo "Image $version already exists" >&2
  exit 1
elif ! grep -Fq "$version: not found" <<<"$result"; then
  echo "$result" >&2
  exit 1
fi

echo "$ref" > dist/digests.txt

cd dist
assets=(*.zip *.tar.gz checksums.txt digests.txt)
gh release upload "$TAG" "${assets[@]}"
# Verify the bytes GitHub stored, including both metadata files, before locking.
api=$(gh release view "$TAG" --json apiUrl --jq .apiUrl)
gh api "$api/assets" | jq -r '.[] | [(.digest | ltrimstr("sha256:")), .name] | join("  ")' \
  | sort > "$RUNNER_TEMP/uploaded"
sha256sum "${assets[@]}" | sort | diff -u - "$RUNNER_TEMP/uploaded"
test "$(gh api "repos/$GITHUB_REPOSITORY/commits/$TAG" --jq .sha)" = "$(git rev-parse HEAD)"
docker buildx imagetools create -t "$version" "$ref"
gh release edit "$TAG" --draft=false
docker buildx imagetools create -t "$IMAGE:latest" "$ref"
