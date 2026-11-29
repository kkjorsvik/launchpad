#!/usr/bin/env bash
# Publish an already built/smoke-tested local image using scoped credentials.
set -euo pipefail
: "${LOCAL_IMAGE:?}" "${ECR_REPOSITORY:?}" "${AWS_REGION:?}" "${GITHUB_SHA:?}"
: "${GITHUB_OUTPUT:?}" "${GITHUB_STEP_SUMMARY:?}"
[[ "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ ]] || exit 1
[[ "$AWS_REGION" == us-east-1 ]] || exit 1
[[ "$ECR_REPOSITORY" =~ ^launchpad/[a-z0-9]+([._/-][a-z0-9]+)*$ ]] || exit 1
account=$(aws sts get-caller-identity --query Account --output text)
[[ "$account" =~ ^[0-9]{12}$ ]] || exit 1
echo "::add-mask::$account"
registry="${account}.dkr.ecr.${AWS_REGION}.amazonaws.com"
image="${registry}/${ECR_REPOSITORY}:${GITHUB_SHA}"
lookup_digest() {
  aws ecr batch-get-image --repository-name "$ECR_REPOSITORY" \
    --image-ids "imageTag=${GITHUB_SHA}" --query 'images[0].imageId.imageDigest' --output text
}
expected=$(lookup_digest)
already=true
if [ "$expected" = None ] || [ -z "$expected" ]; then
  already=false
  trap 'docker logout "$registry" >/dev/null 2>&1 || true' EXIT
  aws ecr get-login-password --region "$AWS_REGION" \
    | docker login --username AWS --password-stdin "$registry"
  docker tag "$LOCAL_IMAGE" "$image"
  docker push "$image"
  repo_digest=$(docker inspect --format '{{index .RepoDigests 0}}' "$image")
  [[ "$repo_digest" == "${registry}/${ECR_REPOSITORY}@"* ]] || exit 1
  expected="${repo_digest##*@}"
fi
[[ "$expected" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "Invalid image digest" >&2; exit 1; }
actual=$(lookup_digest)
[ "$actual" = "$expected" ] || { echo "Registry digest does not match expected image" >&2; exit 1; }
printf 'digest=%s\n' "$actual" >> "$GITHUB_OUTPUT"
{
  echo '### Image published'
  echo
  printf 'Repository: `%s`\n\nCommit: `%s`\n\nDigest: `%s`\n\nAlready published: %s\n' \
    "$ECR_REPOSITORY" "$GITHUB_SHA" "$actual" "$already"
} >> "$GITHUB_STEP_SUMMARY"
