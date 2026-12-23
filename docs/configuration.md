# Configuration

Back to the [README](../README.md).

## Environment variables

The operator supports the following environment variables for configuration:

| Variable | Description | Default |
|----------|-------------|---------|
| `DEFAULT_AUTOTUNE_IMAGE` | Override the default Kruize Autotune container image | Built-in default |
| `DEFAULT_AUTOTUNE_UI_IMAGE` | Override the default Kruize UI container image | Built-in default |
| `DEFAULT_OPTIMIZER_IMAGE` | Override the default Kruize Optimizer container image | Built-in default |
| `FINALIZER_TIMEOUT_SECONDS` | Timeout for finalizer cleanup operations (in seconds) | `30` |

## Running custom Kruize images

The operator deploys three workloads: Kruize itself, the Kruize UI and the optimizer.
Their images come from `DEFAULT_AUTOTUNE_IMAGE`, `DEFAULT_AUTOTUNE_UI_IMAGE` and
`DEFAULT_OPTIMIZER_IMAGE`, set on the operator deployment. The Kruize Custom Resource(CR) has no
image fields to override.

Set them in the namespace the operator runs in: `openshift-tuning`, or `monitoring`
for the `local` overlay. Using the wrong namespace leaves the defaults in place.

If the images are in a private registry, link the pull secret to the `kruize-sa`
service account first:

```sh
oc secrets link kruize-sa <secret> --for=pull
```

How you set the variables depends on how the operator was installed. Use the one
section below that matches your install.

### Installed with `make deploy`

Fill in the `env:` block in
[`config/manager/manager.yaml`](../config/manager/manager.yaml) before deploying, or
set them afterwards:

```sh
kubectl set env deployment/kruize-operator-controller-manager -n <operator-namespace> \
  DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag \
  DEFAULT_AUTOTUNE_UI_IMAGE=my-registry.io/kruize/kruize-ui:custom-tag \
  DEFAULT_OPTIMIZER_IMAGE=my-registry.io/kruize/kruize-optimizer:custom-tag
```

### Installed from OperatorHub

On an OperatorHub install you cannot edit the operator deployment directly. Operator
Lifecycle Manager (OLM), which manages the install, recreates it from the
ClusterServiceVersion (CSV), and it recreates the CSV in turn, so an edit to either
one is reverted. Patch the Subscription instead: that is the resource you own, and
OLM feeds its settings down into the deployment.

```sh
oc -n <operator-namespace> patch subscription <subscription-name> --type merge -p '{
  "spec":{"config":{"env":[
    {"name":"DEFAULT_AUTOTUNE_IMAGE","value":"my-registry.io/kruize/autotune_operator:custom-tag"},
    {"name":"DEFAULT_AUTOTUNE_UI_IMAGE","value":"my-registry.io/kruize/kruize-ui:custom-tag"},
    {"name":"DEFAULT_OPTIMIZER_IMAGE","value":"my-registry.io/kruize/kruize-optimizer:custom-tag"}]}}}'
```

This replaces `spec.config.env` as a whole, so include anything already set, such as
`FINALIZER_TIMEOUT_SECONDS` or proxy settings. Check before and after with:

```sh
oc -n <operator-namespace> get subscription <subscription-name> -o jsonpath='{.spec.config.env}'
```

### Running the operator locally with `make run`

There is no deployment to configure, so set the variables in your shell:

```sh
DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag make run OVERLAY=local
```

### After changing the variables

The operator reads these values when it creates the Kruize workloads, so wait for the
manager to roll out before you create or re-apply a Kruize resource.

```sh
kubectl rollout status deployment/kruize-operator-controller-manager -n <operator-namespace>
```

## Finalizer timeout

`FINALIZER_TIMEOUT_SECONDS` (default `30`) limits how long the operator spends
cleaning up when a Kruize resource is deleted. You are unlikely to need to change it:
Kubernetes garbage-collects everything the operator creates, so the finalizer only
releases the resource.

Set it the same way as the image variables above if required:

```sh
kubectl set env deployment/kruize-operator-controller-manager -n <operator-namespace> \
  FINALIZER_TIMEOUT_SECONDS=60
```
