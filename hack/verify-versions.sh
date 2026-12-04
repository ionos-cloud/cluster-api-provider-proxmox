#!/usr/bin/env bash
# verify-versions.sh checks that versions of special dependencies are
# consistent across the repository and that each tracked version is listed
# in every file that should reference it. Add this to CI via the
# verify-versions Makefile target.

set -euo pipefail

# shellcheck source=hack/helpers.sh
source "$(dirname "$0")/helpers.sh"

HAD_ERRORS=false

fail() {
    local msg="$1"
    echo "ERROR: ${msg}" >&2
    if [[ -n "${GITHUB_ACTIONS:-}" ]]; then
        echo "::error::${msg}" # NOSONAR: workflow commands must go to stdout for GitHub Actions to parse them
    fi
    HAD_ERRORS=true
}

# ---- Go version ----
# go.mod, Dockerfile, and .golangci-kal.yml run.go must all reference the same
# Go version. go.mod uses the full "major.minor.patch" form; the others use
# only "major.minor".

GO_VERSION_ROOT=$(gomod_get_go)
GO_VERSION_MINOR=$(echo "${GO_VERSION_ROOT}" | cut -d. -f1-2)

DOCKERFILE_GO_VERSION=$(dockerfile_get_go)
if [[ "${DOCKERFILE_GO_VERSION}" != "${GO_VERSION_MINOR}" ]]; then
    fail "Go version mismatch: go.mod has '${GO_VERSION_ROOT}' (${GO_VERSION_MINOR}), Dockerfile has '${DOCKERFILE_GO_VERSION}'"
fi

GOLANGCI_KAL_GO_VERSION=$(golangcikal_get_go)
if [[ "${GOLANGCI_KAL_GO_VERSION}" != "${GO_VERSION_MINOR}" ]]; then
    fail "Go version mismatch: go.mod has '${GO_VERSION_ROOT}' (${GO_VERSION_MINOR}), .golangci-kal.yml run.go has '${GOLANGCI_KAL_GO_VERSION}'"
fi

# test.yml's pinned image tag should track go.mod when the matrix's Go
# minor matches (a mismatch means the row is mid-transition).
TESTWORKFLOW_GO_MINOR=$(testworkflow_get_go_minor)
if [[ "${TESTWORKFLOW_GO_MINOR}" == "${GO_VERSION_MINOR}" ]]; then
    TESTWORKFLOW_GO_TAG=$(testworkflow_get_go_tag)
    TESTWORKFLOW_GO_VERSION=$(echo "${TESTWORKFLOW_GO_TAG}" | grep -oE '^[0-9]+\.[0-9]+\.[0-9]+' || true)
    if [[ "${TESTWORKFLOW_GO_VERSION}" != "${GO_VERSION_ROOT}" ]]; then
        fail "Go version mismatch: go.mod has '${GO_VERSION_ROOT}', .github/workflows/test.yml pinned image tag is '${TESTWORKFLOW_GO_TAG}'"
    fi
fi

# The dev container installs the exact go.mod version.

DEVCONTAINER_GO_VERSION=$(devcontainer_get_go)
if [[ -n "${DEVCONTAINER_GO_VERSION}" && "${DEVCONTAINER_GO_VERSION}" != "${GO_VERSION_ROOT}" ]]; then
    fail "Go version mismatch: go.mod has '${GO_VERSION_ROOT}', .devcontainer/devcontainer.json has '${DEVCONTAINER_GO_VERSION}'"
fi

# ---- golangci-lint version ----
# The golangci-lint require directive, replace directive, and .custom-gcl.yaml
# must all use the same version. Dependabot bumps `require` but leaves
# `replace` and `.custom-gcl.yaml` stale; this catches that.

GOLANGCI_REQUIRE=$(gomod_get_require 'github.com/golangci/golangci-lint/v2')
GOLANGCI_REPLACE=$(gomod_get_replace 'github.com/golangci/golangci-lint/v2')
GOLANGCI_CUSTOM=$(customgcl_get_version)
if [[ "${GOLANGCI_REQUIRE}" != "${GOLANGCI_REPLACE}" || "${GOLANGCI_REPLACE}" != "${GOLANGCI_CUSTOM}" ]]; then
    fail "golangci-lint version mismatch: require='${GOLANGCI_REQUIRE}', replace='${GOLANGCI_REPLACE}', .custom-gcl.yaml='${GOLANGCI_CUSTOM}'"
fi

# ---- cluster-api: require and replace ----
# The replace directive in go.mod must pin the same version as the require directive.

CAPI_REQUIRE=$(gomod_get_require 'sigs.k8s.io/cluster-api')
CAPI_REPLACE=$(gomod_get_replace 'sigs.k8s.io/cluster-api')
if [[ "${CAPI_REQUIRE}" != "${CAPI_REPLACE}" ]]; then
    fail "cluster-api version mismatch: require directive has '${CAPI_REQUIRE}', replace directive has '${CAPI_REPLACE}'"
fi

# ---- cluster-api and cluster-api/test ----
# sigs.k8s.io/cluster-api and sigs.k8s.io/cluster-api/test must be the same version.

CAPI_TEST=$(gomod_get_require 'sigs.k8s.io/cluster-api/test')
if [[ "${CAPI_REQUIRE}" != "${CAPI_TEST}" ]]; then
    fail "cluster-api version mismatch: sigs.k8s.io/cluster-api is '${CAPI_REQUIRE}', sigs.k8s.io/cluster-api/test is '${CAPI_TEST}'"
fi

# ---- cluster-api version in test/e2e metadata ----
# The cluster-api version from go.mod must be listed in every e2e contract
# metadata catalog.

if ! e2emetadata_has_release "${CAPI_REQUIRE}"; then
    fail "cluster-api ${CAPI_REQUIRE} is not listed in every e2e metadata catalog"
fi

# ---- k8s.io core package versions ----
# k8s.io/api, k8s.io/apimachinery, and k8s.io/client-go follow the same release
# cycle and must all be at the same effective version. When a replace directive
# overrides a package, the replace version is the effective one; otherwise the
# version from the require block (direct or indirect) is used.

K8S_PKGS=('k8s.io/api' 'k8s.io/apimachinery' 'k8s.io/client-go')

if ! gomod_has_version_match "${K8S_PKGS[@]}"; then
    version_details=""
    for pkg in "${K8S_PKGS[@]}"; do
        version_details+=" ${pkg}=$(gomod_get_version "${pkg}")"
    done
    fail "k8s.io package version mismatch:${version_details}"
fi

# ---- k8s.io/code-generator ----
# k8s.io/code-generator hosts the conversion-gen tool. It's pinned via
# `replace` only. Its target version must match the effective k8s.io
# package version.

CODE_GEN_VER=$(gomod_get_replace 'k8s.io/code-generator')
K8S_EFFECTIVE_VER=$(gomod_get_version 'k8s.io/api')
if [[ "${CODE_GEN_VER}" != "${K8S_EFFECTIVE_VER}" ]]; then
    fail "k8s.io/code-generator version mismatch: k8s.io/api is '${K8S_EFFECTIVE_VER}', replace for k8s.io/code-generator is '${CODE_GEN_VER}'"
fi

# ---- k8s.io and ENVTEST_K8S_VERSION ----
# The Makefile is meant to call gomod_make_envtest to derive ENVTEST_K8S_VERSION.
# This check verifies that it still does.

EXPECTED_ENVTEST=$(gomod_make_envtest)
ENVTEST_VERSION=$(makefile_get_envtest)
if [[ "${EXPECTED_ENVTEST}" != "${ENVTEST_VERSION}" ]]; then
    fail "ENVTEST_K8S_VERSION mismatch: k8s.io/api is '$(gomod_get_version 'k8s.io/api')' but ENVTEST_K8S_VERSION is '${ENVTEST_VERSION}'"
fi

# ---- KUBERNETES_VERSION in e2e config ----
# test/e2e/config files should reference the matching Kubernetes version
# (v1.MINOR.PATCH).

K8S_VERSION=$(gomod_get_version 'k8s.io/api')
split_version "${K8S_VERSION}"
EXPECTED_K8S_VER="v1.${MINOR}.${PATCH}"

E2E_K8S_VER=$(e2econfig_get_k8s)
if [[ "${E2E_K8S_VER}" != "${EXPECTED_K8S_VER}" ]]; then
    fail "KUBERNETES_VERSION mismatch: k8s.io/api is '${K8S_VERSION}', expected KUBERNETES_VERSION '${EXPECTED_K8S_VER}' but e2e config has '${E2E_K8S_VER}'"
fi

# ---- --kubernetes-version in docs ----
# Docs should reference the same Kubernetes version as k8s.io packages.

DOCS_K8S_VER=$(docs_get_k8s)
if [[ $(echo "${DOCS_K8S_VER}" | wc -l) -gt 1 ]]; then
    fail "docs --kubernetes-version inconsistent across files: ${DOCS_K8S_VER//$'\n'/, }"
elif [[ "${DOCS_K8S_VER}" != "${EXPECTED_K8S_VER}" ]]; then
    fail "docs --kubernetes-version mismatch: k8s.io/api is '${K8S_VERSION}', expected '${EXPECTED_K8S_VER}' but docs has '${DOCS_K8S_VER}'"
fi

# ---- cluster-api version in e2e config ----
# The cluster-api provider version in e2e config files should match go.mod.
E2E_CAPI_VER=$(e2econfig_get_capi)
if [[ "${E2E_CAPI_VER}" != "${CAPI_REQUIRE}" ]]; then
    fail "cluster-api version mismatch: go.mod require is '${CAPI_REQUIRE}', but e2e config has '${E2E_CAPI_VER}'"
fi

# ---- capmox release version consistency ----
# clusterctl-settings.json (nextVersion), sonar-project.properties
# (projectVersion), metadata.yaml (releaseSeries), and the e2e sentinel
# must all agree on the upcoming release's major.minor. release.sh keeps
# them in sync; this check catches drift.

CAPMOX_NEXT=$(clusterctl_get_version)
CAPMOX_SONAR=$(sonar_get_version)
CAPMOX_SENTINEL=$(e2econfig_get_capmox)

# clusterctl carries the v-prefix, sonar does not — strip before compare.
if [[ "$(strip_v_prefix "${CAPMOX_NEXT}")" != "${CAPMOX_SONAR}" ]]; then
    fail "capmox version mismatch: clusterctl-settings.json has '${CAPMOX_NEXT}', sonar-project.properties has '${CAPMOX_SONAR}'"
fi

split_version "${CAPMOX_NEXT}"
CAPMOX_MAJOR="${MAJOR}"
CAPMOX_MINOR="${MINOR}"

if ! metadata_has_release "${CAPMOX_MAJOR}" "${CAPMOX_MINOR}"; then
    fail "capmox v${CAPMOX_MAJOR}.${CAPMOX_MINOR} is not listed in metadata.yaml"
fi

EXPECTED_SENTINEL="v${CAPMOX_MAJOR}.${CAPMOX_MINOR}.99"
if [[ "${CAPMOX_SENTINEL}" != "${EXPECTED_SENTINEL}" ]]; then
    fail "capmox e2e sentinel mismatch: clusterctl-settings.json is '${CAPMOX_NEXT}', expected sentinel '${EXPECTED_SENTINEL}' but e2e config has '${CAPMOX_SENTINEL}'"
fi

if [[ "${HAD_ERRORS}" == true ]]; then
    exit 1
fi
