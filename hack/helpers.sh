#!/usr/bin/env bash
# helpers.sh provides shared routines for the hack/ scripts.
# Source this file, do not execute it directly.

# Repo root; resolved at source time unless pre-set by the caller.
REPO_ROOT="${REPO_ROOT:-$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)}"

# sedi performs portable in-place sed (avoids GNU vs BSD sed -i incompatibility).
# Returns 0 if the file was changed, 1 if it was unchanged.
sedi() { local file="$2"; sed -E "$@" > "${file}.tmp" && { cmp -s "${file}" "${file}.tmp" && rm "${file}.tmp" && return 1; mv "${file}.tmp" "${file}"; }; }

# yqsi runs a yq expression against a file in-place.
# Returns 0 if the file was changed, 1 if it was unchanged.
yqsi() { local expr="$1" file="$2"; yq "${expr}" "${file}" > "${file}.tmp" && { cmp -s "${file}" "${file}.tmp" && rm "${file}.tmp" && return 1; mv "${file}.tmp" "${file}"; }; }

# ---- version helpers ----

# ensure_v_prefix adds a leading 'v' if not already present.
ensure_v_prefix() { local v="$1"; [[ "${v}" == v* ]] && echo "${v}" || echo "v${v}"; return; }

# strip_v_prefix removes a leading 'v' if present.
strip_v_prefix() { local v="$1"; echo "${v#v}"; return; }

# validate_semver exits with an error if the argument is not a valid version.
# Accepts major.minor.patch with an optional pre-release suffix (e.g. -rc.0)
# and an optional leading 'v' prefix.
validate_semver() {
    local raw="$1"
    local v; v=$(strip_v_prefix "${raw}")
    if ! [[ "${v}" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.\-]*)?$ ]]; then
        echo "ERROR: invalid version format '${raw}'" >&2
        echo "Expected: major.minor.patch[-prerelease] (e.g. 1.11.0 or v0.9.0-rc.0)" >&2
        exit 1
    fi
    return
}

# validate_sha256 exits with an error if the argument is not a valid sha256
# digest, with or without a leading "sha256:" prefix.
validate_sha256() {
    local raw="$1" v
    v="${raw#sha256:}"
    if ! [[ "${v}" =~ ^[0-9a-f]{64}$ ]]; then
        echo "ERROR: invalid sha256 digest '${raw}'" >&2
        echo "Expected: 64 hex characters, with or without a 'sha256:' prefix" >&2
        exit 1
    fi
    return
}

# validate_capi exits with an error if the argument is not a valid cluster-api
# contract version.
# Accepts v1betaN (e.g. v1beta2).
validate_capi() {
    local contract="$1"
    if ! [[ "${contract}" =~ ^v1beta[0-9]+$ ]]; then
        echo "ERROR: invalid cluster-api contract '${contract}'" >&2
        echo "Expected: v1betaN (e.g. v1beta2)" >&2
        exit 1
    fi
    return
}

# split_version sets MAJOR, MINOR and PATCH for a semver string, ignoring a
# leading 'v' and any pre-release suffix (-rc.0, -beta.1, ...).
split_version() {
    local ver="$1" no_v
    no_v=$(strip_v_prefix "${ver}")
    no_v="${no_v%%-*}"
    # These globals are used by callers after invoking split_version.
    # shellcheck disable=SC2034
    MAJOR=$(echo "${no_v}" | cut -d. -f1)
    # shellcheck disable=SC2034
    MINOR=$(echo "${no_v}" | cut -d. -f2)
    # shellcheck disable=SC2034
    PATCH=$(echo "${no_v}" | cut -d. -f3)
    return
}

# version_gte returns 0 when version $1 >= version $2 (semver, optional v prefix).
# Compares major, minor, patch numerically; ignores pre-release suffixes.
version_gte() {
    local a b
    a=$(strip_v_prefix "${1%%-*}")
    b=$(strip_v_prefix "${2%%-*}")
    local -a va vb
    IFS=. read -ra va <<< "${a}"
    IFS=. read -ra vb <<< "${b}"
    local i na nb
    for i in 0 1 2; do
        na="${va[$i]:-0}"; nb="${vb[$i]:-0}"
        if (( na > nb )); then return 0; fi
        if (( na < nb )); then return 1; fi
    done
    return 0
}

# ---- go.mod getters ----

# gomod_get_go returns the Go version from go.mod (e.g. "1.25.0").
gomod_get_go() {
    awk '/^go /{print $2; exit}' "${REPO_ROOT}/go.mod"
    return
}

# gomod_get_require returns the version of a package from a require
# directive in go.mod (direct or indirect).
# Returns empty string if not found or if go list errors.
gomod_get_require() {
    local pkg="$1"
    (cd "${REPO_ROOT}" && go list -m -f '{{.Version}}' "${pkg}" 2>/dev/null) || true
    return
}

# gomod_get_replace returns the target version from a replace directive
# for the given package in go.mod.
# Returns empty string if not found or if there is no replace for this package.
gomod_get_replace() {
    local pkg="$1"
    (cd "${REPO_ROOT}" && go list -m -f '{{if .Replace}}{{.Replace.Version}}{{end}}' "${pkg}" 2>/dev/null) || true
    return
}

# gomod_get_version returns the effective version of a Go module as seen by
# the build, taking replace directives into account.
gomod_get_version() {
    local pkg="$1"
    (cd "${REPO_ROOT}" && go list -m -f '{{if .Replace}}{{.Replace.Version}}{{else}}{{.Version}}{{end}}' "${pkg}" 2>/dev/null) || true
    return
}

# gomod_has_version_match returns 0 when all listed packages resolve
# to the same effective version.
gomod_has_version_match() {
    if [[ $# -eq 0 ]]; then return 0; fi
    local versions=()
    for pkg in "$@"; do
        versions+=("$(gomod_get_version "${pkg}")")
    done
    local count
    count=$(printf '%s\n' "${versions[@]}" | sort -u | wc -l)
    [[ "${count}" -le 1 ]]
}

# gomod_make_envtest returns the ENVTEST_K8S_VERSION derived from the
# effective k8s.io/api version in go.mod (e.g. "1.32").
gomod_make_envtest() {
    local ver
    ver=$(gomod_get_version 'k8s.io/api')
    if [[ -z "${ver}" ]]; then
        echo "ERROR: k8s.io/api not found in go.mod" >&2
        return 1
    fi
    split_version "${ver}"
    echo "1.${MINOR}"
    return
}

# ---- go.mod setters ----
# Helpers that accept packages take the version as the first argument followed
# by one or more package names: gomod_set_require <version> <pkg>...

# gomod_set_go updates the "go X.Y.Z" directive in go.mod.
gomod_set_go() {
    local new="$1" old
    old=$(gomod_get_go)
    (cd "${REPO_ROOT}" && go mod edit -go="${new}")
    if [[ "${old}" != "${new}" ]]; then echo "go.mod: Updated go ${old} to ${new}"; fi
    return
}

# gomod_set_require updates one or more package versions in the require block.
# Usage: gomod_set_require <version> <pkg>...
gomod_set_require() {
    local new="$1"; shift
    local args=() msgs=()
    for pkg in "$@"; do
        local old
        old=$(gomod_get_require "${pkg}" 2>/dev/null || true)
        args+=("-require=${pkg}@${new}")
        if [[ -z "${old}" ]]; then
            msgs+=("go.mod: Added require ${pkg} ${new}")
        elif [[ "${old}" != "${new}" ]]; then
            msgs+=("go.mod: Updated require ${pkg} ${old} to ${new}")
        fi
    done
    (cd "${REPO_ROOT}" && go mod edit "${args[@]}")
    if [[ ${#msgs[@]} -gt 0 ]]; then printf '%s\n' "${msgs[@]}"; fi
    return
}

# gomod_add_replace adds or updates replace directives for one or more packages.
# Usage: gomod_add_replace <version> <pkg>...
gomod_add_replace() {
    local new="$1"; shift
    local args=() msgs=()
    for pkg in "$@"; do
        local old
        old=$(gomod_get_replace "${pkg}")
        args+=("-replace=${pkg}=${pkg}@${new}")
        if [[ -z "${old}" ]]; then
            msgs+=("go.mod: Added replace ${pkg} => ${pkg} ${new}")
        elif [[ "${old}" != "${new}" ]]; then
            msgs+=("go.mod: Updated replace ${pkg} ${old} to ${new}")
        fi
    done
    (cd "${REPO_ROOT}" && go mod edit "${args[@]}")
    if [[ ${#msgs[@]} -gt 0 ]]; then printf '%s\n' "${msgs[@]}"; fi
    return
}

# gomod_del_replace removes replace directives for one or more packages.
# Usage: gomod_del_replace <pkg>...
gomod_del_replace() {
    local args=() msgs=()
    for pkg in "$@"; do
        local old
        old=$(gomod_get_replace "${pkg}")
        if [[ -n "${old}" ]]; then
            args+=("-dropreplace=${pkg}")
            msgs+=("go.mod: Removed replace ${pkg} ${old}")
        fi
    done
    if [[ ${#args[@]} -gt 0 ]]; then
        (cd "${REPO_ROOT}" && go mod edit "${args[@]}")
        printf '%s\n' "${msgs[@]}"
    fi
    return
}

# gomod_tidy runs go mod tidy from the repo root.
gomod_tidy() {
    (cd "${REPO_ROOT}" && go mod tidy)
    return
}

# ---- version extraction: other files ----

# dockerfile_get_go returns the Go major.minor from the Dockerfile
# base image (e.g. "1.25").
dockerfile_get_go() {
    awk '/^FROM golang:[0-9]+\.[0-9]+/{match($0, /[0-9]+\.[0-9]+/); print substr($0, RSTART, RLENGTH); exit}' "${REPO_ROOT}/Dockerfile"
    return
}

# golangcikal_get_go returns the Go major.minor from the run.go field in
# .golangci-kal.yml (e.g. "1.25"). Returns empty string if the file does
# not exist.
golangcikal_get_go() {
    local f="${REPO_ROOT}/.golangci-kal.yml"
    if [[ -f "${f}" ]]; then
        yq '.run.go' "${f}"
    fi
    return
}

# DEVCONTAINER_FILE pins the Go toolchain installed in the dev container, on
# the line marked with a "// hack/bump-go.sh" comment.
DEVCONTAINER_FILE="${REPO_ROOT}/.devcontainer/devcontainer.json"

# devcontainer_get_go returns the full Go version from the marked line of
# devcontainer.json (e.g. "1.26.4"). Returns empty string if the file does
# not exist.
devcontainer_get_go() {
    if [[ -f "${DEVCONTAINER_FILE}" ]]; then
        awk -F'"' '/\/\/ hack\/bump-go\.sh/{print $4; exit}' "${DEVCONTAINER_FILE}"
    fi
    return
}

# TEST_WORKFLOW_FILE pins the Go container image used by the test-go job.
TEST_WORKFLOW_FILE="${REPO_ROOT}/.github/workflows/test.yml"

# testworkflow_get_go_minor returns the Go major.minor of the active test-go
# matrix entry (e.g. "1.26"). Returns empty string if the file does not exist.
testworkflow_get_go_minor() {
    if [[ -f "${TEST_WORKFLOW_FILE}" ]]; then
        awk '/^[[:space:]]*- go: "/{match($0, /[0-9]+\.[0-9]+/); print substr($0, RSTART, RLENGTH); exit}' "${TEST_WORKFLOW_FILE}"
    fi
    return
}

# testworkflow_get_go_tag returns the image tag comment of the active
# test-go matrix entry (e.g. "1.26.4-trixie").
testworkflow_get_go_tag() {
    if [[ -f "${TEST_WORKFLOW_FILE}" ]]; then
        awk '/^[[:space:]]*image: golang@sha256:/{sub(/.*# /, ""); print; exit}' "${TEST_WORKFLOW_FILE}"
    fi
    return
}

# testworkflow_get_go_digest returns the pinned sha256 digest (without the
# "sha256:" prefix) of the active test-go matrix entry.
testworkflow_get_go_digest() {
    if [[ -f "${TEST_WORKFLOW_FILE}" ]]; then
        awk '/^[[:space:]]*image: golang@sha256:/{match($0, /sha256:[0-9a-f]+/); print substr($0, RSTART+7, RLENGTH-7); exit}' "${TEST_WORKFLOW_FILE}"
    fi
    return
}

# docker_resolve_digest resolves the sha256 digest (without the "sha256:"
# prefix) of a Docker image reference such as "golang:1.26.4-trixie".
docker_resolve_digest() {
    local image="$1" digest
    digest=$(docker buildx imagetools inspect "${image}" --format '{{json .Manifest}}' | yq -p json '.digest')
    digest="${digest#sha256:}"
    if ! [[ "${digest}" =~ ^[0-9a-f]{64}$ ]]; then
        echo "ERROR: failed to resolve digest for ${image}" >&2
        return 1
    fi
    echo "${digest}"
    return
}

# customgcl_get_version returns the golangci-lint version from .custom-gcl.yaml
# (e.g. "v2.9.0"). Returns empty string if the file does not exist.
customgcl_get_version() {
    local f="${REPO_ROOT}/.custom-gcl.yaml"
    if [[ -f "${f}" ]]; then
        yq '.version' "${f}"
    fi
    return
}

# makefile_get_envtest returns the ENVTEST_K8S_VERSION value from the
# Makefile (e.g. "1.32").
makefile_get_envtest() {
    make -C "${REPO_ROOT}" --no-print-directory print-envtest-ver 2>/dev/null
    return
}

# ---- version update: other files ----
# Each function updates a version in a file, prints "file: Updated … old to new"
# when a change is made, and stays silent on no-op.

# dockerfile_set_go updates the Go major.minor in the Dockerfile base image.
dockerfile_set_go() {
    local new="$1" old
    old=$(dockerfile_get_go)
    if sedi "s/^(FROM golang:)[0-9]+\.[0-9]+(.*)/\1${new}\2/" "${REPO_ROOT}/Dockerfile"; then
        echo "Dockerfile: Updated golang:${old} to golang:${new}"
    fi
    return
}

# golangcikal_set_go updates the Go major.minor in .golangci-kal.yml run.go.
# The value is kept as a double-quoted string (e.g. "1.25") so golangci-lint
# parses it as a string rather than a float.
golangcikal_set_go() {
    local new="$1" f="${REPO_ROOT}/.golangci-kal.yml" old
    if [[ -f "${f}" ]]; then
        old=$(golangcikal_get_go)
        if yqsi ".run.go = \"${new}\" | .run.go style=\"double\"" "${f}"; then
            echo ".golangci-kal.yml: Updated Go ${old} to ${new}"
        fi
    fi
    return
}

# devcontainer_set_go updates the Go version on the marked line of devcontainer.json.
devcontainer_set_go() {
    local new="$1" old
    if [[ ! -f "${DEVCONTAINER_FILE}" ]]; then return; fi
    old=$(devcontainer_get_go)
    if sedi "/\/\/ hack\/bump-go\.sh/ s/\"${old}\"/\"${new}\"/" "${DEVCONTAINER_FILE}"; then
        echo ".devcontainer/devcontainer.json: Updated Go ${old} to ${new}"
    fi
    return
}

# testworkflow_set_go_image writes the pinned Go image digest for the
# active test-go matrix entry, given a new Go version. If a digest is
# given, it's used as-is; otherwise it's resolved via docker_resolve_digest.
# Only takes effect when the version's major.minor matches the entry
# already active.
# Usage: testworkflow_set_go_image <new-version> [<digest>]
testworkflow_set_go_image() {
    local new="$1" given_digest="${2:-}" new_minor active_minor old_tag old_digest suffix new_tag new_digest
    if [[ ! -f "${TEST_WORKFLOW_FILE}" ]]; then return; fi

    new_minor=$(echo "${new}" | cut -d. -f1-2)
    active_minor=$(testworkflow_get_go_minor)
    if [[ "${active_minor}" != "${new_minor}" ]]; then return; fi

    old_tag=$(testworkflow_get_go_tag)
    old_digest=$(testworkflow_get_go_digest)
    suffix=$(echo "${old_tag}" | sed -E 's/^[0-9]+\.[0-9]+\.[0-9]+//')
    new_tag="${new}${suffix}"
    if [[ -n "${given_digest}" ]]; then
        new_digest="${given_digest#sha256:}"
    else
        new_digest=$(docker_resolve_digest "golang:${new_tag}")
    fi

    if sedi "s/^([[:space:]]*image: golang@sha256:)[0-9a-f]+( # ).*/\1${new_digest}\2${new_tag}/" "${TEST_WORKFLOW_FILE}"; then
        echo ".github/workflows/test.yml: Updated golang@sha256:${old_digest} (${old_tag}) to golang@sha256:${new_digest} (${new_tag})"
    fi
    return
}

# customgcl_set_version updates the version field in .custom-gcl.yaml.
customgcl_set_version() {
    local new="$1" f="${REPO_ROOT}/.custom-gcl.yaml" old
    if [[ -f "${f}" ]]; then
        old=$(customgcl_get_version)
        if sedi "s/^(version:) .+/\1 ${new}/" "${f}"; then
            echo ".custom-gcl.yaml: Updated golangci-lint ${old} to ${new}"
        fi
    fi
    return
}

# ---- version extraction: release files ----

# clusterctl_get_version returns the capmox nextVersion from
# clusterctl-settings.json (e.g. "v0.8.1"). Returns empty string if the
# file does not exist.
clusterctl_get_version() {
    local f="${REPO_ROOT}/clusterctl-settings.json"
    if [[ -f "${f}" ]]; then
        yq -oy '.config.nextVersion' "${f}"
    fi
    return
}

# clusterctl_set_version updates nextVersion in clusterctl-settings.json.
# The input is the full v-prefixed version (e.g. "v0.8.2" or "v0.9.0-rc.0").
clusterctl_set_version() {
    local new="$1" f="${REPO_ROOT}/clusterctl-settings.json" old
    if [[ -f "${f}" ]]; then
        old=$(clusterctl_get_version)
        if yqsi ".config.nextVersion = \"${new}\"" "${f}"; then
            echo "clusterctl-settings.json: Updated nextVersion ${old} to ${new}"
        fi
    fi
    return
}

# sonar_get_version returns the sonar.projectVersion value from
# sonar-project.properties (e.g. "0.8.1"). Returns empty string if the file
# does not exist.
sonar_get_version() {
    local f="${REPO_ROOT}/sonar-project.properties"
    if [[ -f "${f}" ]]; then
        awk -F= '/^sonar\.projectVersion=/{print $2; exit}' "${f}"
    fi
    return
}

# sonar_set_version updates sonar.projectVersion in sonar-project.properties.
# The input is the bare version string without a v-prefix (e.g. "0.8.2").
sonar_set_version() {
    local new="$1" f="${REPO_ROOT}/sonar-project.properties" old
    if [[ -f "${f}" ]]; then
        old=$(sonar_get_version)
        if sedi "s/^(sonar\.projectVersion=).+/\1${new}/" "${f}"; then
            echo "sonar-project.properties: Updated sonar.projectVersion ${old} to ${new}"
        fi
    fi
    return
}

# ---- version extraction: e2e config ----

# E2E config files contain KUBERNETES_VERSION defaults and CAPI provider
# version references that need to stay in sync with go.mod.
E2E_CONFIG_DIR="${REPO_ROOT}/test/e2e/config"

# e2econfig_get_k8s returns the default KUBERNETES_VERSION from the first
# e2e config file (e.g. "v1.32.2").
e2econfig_get_k8s() {
    yq '.variables.KUBERNETES_VERSION | match("v[0-9]+\.[0-9]+\.[0-9]+") | .string' "${E2E_CONFIG_DIR}/proxmox-ci.yaml"
    return
}

# e2econfig_set_k8s updates the KUBERNETES_VERSION default in all e2e config
# files and prints a confirmation message.
e2econfig_set_k8s() {
    local new="$1" old changed=false
    old=$(e2econfig_get_k8s)
    for f in "${E2E_CONFIG_DIR}/proxmox-ci.yaml" "${E2E_CONFIG_DIR}/proxmox-dev.yaml"; do
        # shellcheck disable=SC2016 # literal ${KUBERNETES_VERSION:-...} is intentional
        if [[ -f "${f}" ]] && yqsi '.variables.KUBERNETES_VERSION = "${KUBERNETES_VERSION:-'"${new}"'}"' "${f}"; then
            changed=true
        fi
    done
    if [[ "${changed}" == true ]]; then echo "test/e2e/config: Updated KUBERNETES_VERSION ${old} to ${new}"; fi
    return
}

# e2econfig_get_capi returns the cluster-api provider version from the first
# e2e config file (e.g. "v1.10.4").
e2econfig_get_capi() {
    yq '.providers[] | select(.type == "CoreProvider") | .versions[0].name' "${E2E_CONFIG_DIR}/proxmox-ci.yaml"
    return
}

# e2econfig_get_capmox returns the capmox provider sentinel from the first
# e2e config file (e.g. "v0.8.99"). This sentinel uses the current release
# major.minor with a fixed .99 patch component to denote "the development
# version of this series".
e2econfig_get_capmox() {
    yq '.providers[] | select(.type == "InfrastructureProvider") | .versions[0].name' "${E2E_CONFIG_DIR}/proxmox-ci.yaml"
    return
}

# e2econfig_set_capmox updates the capmox provider sentinel in all e2e
# config files. The input is the target sentinel string (e.g. "v0.9.99").
e2econfig_set_capmox() {
    local new="$1" old changed=false
    old=$(e2econfig_get_capmox)
    if [[ -z "${old}" ]]; then return; fi
    for f in "${E2E_CONFIG_DIR}/proxmox-ci.yaml" "${E2E_CONFIG_DIR}/proxmox-dev.yaml"; do
        if [[ -f "${f}" ]] && yqsi '(.providers[] | select(.type == "InfrastructureProvider") | .versions[0].name) = "'"${new}"'"' "${f}"; then
            changed=true
        fi
    done
    if [[ "${changed}" == true ]]; then echo "test/e2e/config: Updated capmox ${old} to ${new}"; fi
    return
}

# e2econfig_set_capi updates the cluster-api provider version in all e2e
# config files, including both the provider name and download URL.
e2econfig_set_capi() {
    local new="$1" old old_escaped changed=false
    old=$(e2econfig_get_capi)
    if [[ -z "${old}" ]]; then return; fi
    old_escaped="${old//./\\.}"
    for f in "${E2E_CONFIG_DIR}/proxmox-ci.yaml" "${E2E_CONFIG_DIR}/proxmox-dev.yaml"; do
        if [[ -f "${f}" ]] && yqsi '
              (.providers[].versions[] | select(.value | test("cluster-api/releases/download"))) |=
                (.name = "'"${new}"'" | .value = (.value | sub("'"${old_escaped}"'", "'"${new}"'")))
            ' "${f}"; then
            changed=true
        fi
    done
    if [[ "${changed}" == true ]]; then echo "test/e2e/config: Updated cluster-api ${old} to ${new}"; fi
    return
}

# ---- version extraction: docs kubernetes-version ----

# docs_get_k8s returns the sorted unique --kubernetes-version values found in
# docs, one per line (e.g. "v1.31.6"). Returns empty string if not found.
# A multi-line result signals inconsistency across docs files.
docs_get_k8s() {
    grep -Eroh -- '--kubernetes-version v[0-9]+\.[0-9]+\.[0-9]+' "${REPO_ROOT}/docs/" 2>/dev/null \
        | awk '{print $2}' | sort -u || true
    return
}

# docs_set_k8s updates all --kubernetes-version references in docs and prints
# a confirmation message.
docs_set_k8s() {
    local new="$1" changed=false
    while IFS= read -r f; do
        if grep -q -- '--kubernetes-version v[0-9]' "${f}" && sedi "s/(--kubernetes-version )v[0-9]+\.[0-9]+\.[0-9]+/\1${new}/g" "${f}"; then
            changed=true
        fi
    done < <(find "${REPO_ROOT}/docs" -name '*.md' -type f)
    if [[ "${changed}" == true ]]; then echo "docs: Updated --kubernetes-version references to ${new}"; fi
    return
}

# ---- version extraction: metadata.yaml ----

# Top-level metadata.yaml is the source of truth for the contract version
# that the current release adheres to.
METADATA_FILE="${REPO_ROOT}/metadata.yaml"
# CAPI_CONTRACT is the cluster-api contract capmox targets. Override via the
# environment to work with a future contract (e.g. a v1beta3 port); defaults
# to the contract capmox currently implements. Reserved for metadata.yaml
# verification and release tooling.
# shellcheck disable=SC2034  # consumed by sourcing scripts; checks land next
CAPI_CONTRACT="${CAPI_CONTRACT:-v1beta2}"

# metadata_latest_contract returns the contract version of the releaseSeries
# entry with the highest major.minor in the top-level metadata.yaml (e.g.
# "v1beta1"). This is the contract the project currently implements.
metadata_latest_contract() {
    yq '[.releaseSeries[] | {"v": ((.major * 1000) + .minor), "contract": .contract}] | sort_by(.v) | reverse | .[0].contract' "${METADATA_FILE}"
    return
}

# metadata_has_release returns 0 when a releaseSeries entry with the
# given major and minor version already exists in the top-level metadata.yaml
# (the capmox release catalog).
metadata_has_release() {
    local major="$1" minor="$2"
    yq -e '.releaseSeries[] | select(.major == '"${major}"' and .minor == '"${minor}"')' "${METADATA_FILE}" > /dev/null 2>&1
    return
}

# metadata_add_release appends a new releaseSeries entry to the top-level
# metadata.yaml (chronological order, newest last) and prints a confirmation
# message.
metadata_add_release() {
    local major="$1" minor="$2" contract="$3"
    yq -i '.releaseSeries += [{"major": '"${major}"', "minor": '"${minor}"', "contract": "'"${contract}"'"}]' "${METADATA_FILE}"
    echo "metadata.yaml: Added releaseSeries entry for v${major}.${minor} (${contract})"
    return
}

# e2emetadata_contracts lists the cluster-api contract catalogs under
# test/e2e/data/shared (one directory per contract, e.g. v1beta1, v1beta2).
# The directory name is the contract version.
e2emetadata_contracts() {
    local d
    for d in "${REPO_ROOT}"/test/e2e/data/shared/v1beta*/; do
        [[ -d "${d}" ]] || continue
        basename "${d}"
    done
    return
}

# e2emetadata_contract_has_release returns 0 when a releaseSeries entry with the
# given major and minor exists in the named contract's e2e metadata catalog.
e2emetadata_contract_has_release() {
    local major="$1" minor="$2" contract="$3"
    yq -e '.releaseSeries[] | select(.major == '"${major}"' and .minor == '"${minor}"')' \
        "${REPO_ROOT}/test/e2e/data/shared/${contract}/metadata.yaml" > /dev/null 2>&1
    return
}

# e2emetadata_contract_add_release prepends a releaseSeries entry to the named
# contract's e2e metadata catalog (newest first) and prints a confirmation.
e2emetadata_contract_add_release() {
    local major="$1" minor="$2" contract="$3"
    local rel="test/e2e/data/shared/${contract}/metadata.yaml"
    yq -i '.releaseSeries = [{"major": '"${major}"', "minor": '"${minor}"', "contract": "'"${contract}"'"}] + .releaseSeries' \
        "${REPO_ROOT}/${rel}"
    echo "${rel}: Added releaseSeries entry for v${major}.${minor} (${contract})"
    return
}

# e2emetadata_add_release adds a releaseSeries entry for the given version's
# major.minor to every contract catalog missing it, each entry tagged with its
# catalog's contract.
e2emetadata_add_release() {
    local ver="$1" major minor contract
    split_version "${ver}"
    major="${MAJOR}"; minor="${MINOR}"
    while IFS= read -r contract; do
        if ! e2emetadata_contract_has_release "${major}" "${minor}" "${contract}"; then
            e2emetadata_contract_add_release "${major}" "${minor}" "${contract}"
        fi
    done < <(e2emetadata_contracts)
    return
}

# e2emetadata_has_release returns 0 when the given version's major.minor is
# listed in every contract catalog. On failure it reports the catalogs missing
# the entry.
e2emetadata_has_release() {
    local ver="$1" major minor contract
    local missing=()
    split_version "${ver}"
    major="${MAJOR}"; minor="${MINOR}"
    while IFS= read -r contract; do
        if ! e2emetadata_contract_has_release "${major}" "${minor}" "${contract}"; then
            missing+=("${contract}")
        fi
    done < <(e2emetadata_contracts)
    if [[ ${#missing[@]} -gt 0 ]]; then
        echo "v${major}.${minor} missing from e2e metadata catalog(s): ${missing[*]}" >&2
        return 1
    fi
    return 0
}
