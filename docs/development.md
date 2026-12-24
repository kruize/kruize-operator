# Building, development and testing

Back to the [README](../README.md). See
[Prerequisites](../README.md#prerequisites) for required tools and versions.

## Building

`make build` compiles the controller manager to `bin/manager`. It runs `manifests`,
`generate`, `fmt` and `vet` first, so it is also the quickest way to check that a change
builds.

`make generate manifests` runs code and YAML generation only — deepcopy methods, CRDs and
the RBAC role. It does not compile anything.

`make docker-build IMG=<registry>/kruize-operator:tag` will build an OCI image. If `IMG`
is not specified, the default image from the Makefile will be used.

`make bundle` will create an OLM bundle in the `bundle/` directory. `make bundle-build`
will create an OCI image of this bundle.

`make catalog-build` will build an OCI image of the operator catalog.

### Automated build and push script

For a streamlined build and push workflow with prerequisite checks and version
management, use the provided script:

```sh
./scripts/operator_build_and_push.sh -o <operator_image> -b <bundle_image>
```

Example:

```sh
./scripts/operator_build_and_push.sh -o quay.io/kruize/kruize-operator:0.0.5 -b quay.io/kruize/kruize-operator-bundle:0.0.5
```

This script will:

- Check prerequisites (including downloading operator-sdk if not available)
- Update version files automatically
- Build and push both operator and bundle images
- Verify the images after pushing

For more details, see
[`scripts/operator_build_and_push.sh`](../scripts/operator_build_and_push.sh).

## Development

Run the operator locally:

```sh
make run
```

This runs the controller manager as a process on your local machine. Note that it will
not have access to certain in-cluster resources.

## Testing

**Run unit tests:**

```sh
make test
```

**Run end-to-end tests:**

The `test-e2e` target supports optional flags for customizing the test environment:

```sh
# Default (OpenShift cluster)
make test-e2e
```

This requires a Kubernetes or OpenShift cluster. Recommended: Minikube, KIND, or
OpenShift.

**For detailed testing documentation**, see
[Operator Tests Documentation](../test/Operator_tests.md).
