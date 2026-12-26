#!/usr/bin/env bash
# Rolls the official image of the latest release over to the one built from the working tree in a
# throwaway Kubernetes cluster (k3d), and back, while clients keep using the gateway (TestKubernetes).
#
#   tests/upgrade/kubernetes.sh
#
# BASELINE=<tag> chooses the release. MANIFOLD_IMAGE=<image> is used instead of building ./Dockerfile.
# Arguments are passed to `go test`. Needs go, git (with tags), docker, k3d and kubectl.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
CLUSTER="manifold-upgrade-$$"
# Named after this run, so that runs side by side do not replace each other's images.
BASELINE_IMAGE="manifold:upgrade-$$-baseline"
CURRENT_IMAGE="manifold:upgrade-$$-current"
names=("$BASELINE_IMAGE" "$CURRENT_IMAGE")
K3S_IMAGE="rancher/k3s:v1.37.4-k3s1@sha256:df13d70f3ae9f8b4fc60516ef6c78d6f7da7367e41016611ed9a7f2e9b804f9a"
REDIS_IMAGE="redis:8.6-alpine@sha256:5624857f9a20b7d187dcf8d14b2aa7a5e4bf853ffb8658ceb83b6dfa74d6ab22"

. "$ROOT/tests/upgrade/baseline.sh"
cleanup() {
  k3d cluster delete "$CLUSTER" >/dev/null 2>&1 || true
  docker rmi "${names[@]}" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

echo "==> preparing the images of $BASELINE and the working tree"
docker pull --quiet "ghcr.io/nonchan7720/manifold:$BASELINE"
docker tag "ghcr.io/nonchan7720/manifold:$BASELINE" "$BASELINE_IMAGE"
if [ -n "${MANIFOLD_IMAGE:-}" ]; then
  docker tag "$MANIFOLD_IMAGE" "$CURRENT_IMAGE"
else
  docker build --quiet --tag "$CURRENT_IMAGE" "$ROOT"
fi

echo "==> starting a cluster"
options=(--k3s-arg "--disable=traefik,metrics-server,local-storage@server:0")
# The kubelet stops scheduling when the disk is 85-90% full, however much space that leaves.
options+=(--k3s-arg "--kubelet-arg=eviction-hard=imagefs.available<1%,nodefs.available<1%@server:0")
# The kubelet refuses to run on cgroup v1 unless told otherwise.
[ "$(docker info --format '{{.CgroupVersion}}')" = 1 ] \
  && options+=(--k3s-arg "--kubelet-arg=fail-cgroupv1=false@server:0")
k3d cluster create "$CLUSTER" --image "$K3S_IMAGE" --no-lb --wait --timeout 120s \
  --port "127.0.0.1:0:30081@server:0:direct" --kubeconfig-update-default=false "${options[@]}"
SERVER="k3d-$CLUSTER-server-0"

# Loaded from docker, so that the cluster does not need to reach a registry. The images k3s itself runs
# are asked of the running k3s, because they change with its version.
pause="$(docker exec "$SERVER" k3s agent --help | sed -n 's/.*--pause-image .*default: "\([^"]*\)".*/\1/p')"
coredns=""
for _ in $(seq 1 60); do
  coredns="$(docker exec "$SERVER" sed -n 's/^ *image: "\{0,1\}\([^" ]*\)"\{0,1\}$/\1/p' \
    /var/lib/rancher/k3s/server/manifests/coredns.yaml 2>/dev/null || true)"
  [ -n "$coredns" ] && break
  sleep 1
done
if [ -z "$pause" ] || [ -z "$coredns" ]; then
  echo "cannot tell which images $K3S_IMAGE runs (pause: '$pause', coredns: '$coredns')" >&2
  exit 1
fi
IMAGES=("$pause" "$coredns" "$REDIS_IMAGE")
sources=("ghcr.io/nonchan7720/manifold:$BASELINE" "$CURRENT_IMAGE")
for i in "${!IMAGES[@]}"; do
  docker pull --quiet "${IMAGES[$i]}"
  docker tag "${IMAGES[$i]}" "manifold:upgrade-$$-$i"
  names+=("manifold:upgrade-$$-$i")
  sources+=("${IMAGES[$i]}")
done
mkdir "$WORK/images"
platform="$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')"
for i in "${!names[@]}"; do
  tar="$WORK/images/$i.tar"
  # Docker keeps the index of a multi-platform image but only one of the platforms, and the import fails
  # on the missing ones.
  docker save --platform "$platform" --output "$tar" "${names[$i]}" && continue
  # Docker 29.4 does not download a layer that another image has already unpacked, even when that image
  # has it compressed differently, and then cannot save it. The builder downloads what is missing.
  echo "saving ${sources[$i]} with docker build instead" >&2
  echo "FROM ${sources[$i]}" | docker build --quiet --platform "$platform" \
    --output "type=docker,name=${names[$i]},dest=$tar" -
done
k3d image import --cluster "$CLUSTER" "$WORK"/images/*.tar
# Given their real names only inside the cluster, so that the tags in docker stay as they were.
for i in "${!IMAGES[@]}"; do
  name="${IMAGES[$i]%@*}"
  [[ "$name" == */* ]] || name="library/$name"
  docker exec "$SERVER" \
    ctr --namespace k8s.io images tag --force "docker.io/library/manifold:upgrade-$$-$i" "docker.io/$name"
done
export KUBECONFIG="$WORK/kubeconfig"
k3d kubeconfig get "$CLUSTER" >"$KUBECONFIG"
kubectl --namespace kube-system rollout status deployment/coredns --timeout 120s
address="$(docker port "$SERVER" 30081)"

echo "==> rolling over and back"
cd "$ROOT"
MANIFOLD_KUBERNETES_URL="http://$address" MANIFOLD_BASELINE_VERSION="$BASELINE" \
  MANIFOLD_BASELINE_IMAGE="$BASELINE_IMAGE" MANIFOLD_CURRENT_IMAGE="$CURRENT_IMAGE" \
  go test -count=1 -timeout 10m -run '^TestKubernetes$' "$@" ./tests/upgrade
