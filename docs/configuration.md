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

## Running custom operand images

Operand images are chosen by the operator, not by the Kruize CR — the CR has no image
fields. This is deliberate: the operand runs as `kruize-sa`, which holds cluster-wide
grants, so choosing its image is a cluster-admin action rather than a CR-author one.
(`spec.autotune_image`, `spec.autotune_ui_image` and `spec.optimizer_image` were removed
from the CRD. Depending on the client, a CR that still sets one is either rejected
(`kubectl` strict validation) or has the field silently dropped. Either way it has no
effect.)

Set the three variables on the **operator deployment**. Pick the method that matches how
the operator was installed.

**Installed with `make deploy`** — either fill in the env block in
[`config/manager/manager.yaml`](../config/manager/manager.yaml) before deploying, or set
it afterwards:

Both commands below target the namespace the **operator** is installed in —
`openshift-tuning` by default, `monitoring` for the `local` overlay. Substitute your
own if it differs; targeting the wrong namespace silently leaves the defaults in place.

```sh
kubectl set env deployment/kruize-operator-controller-manager -n <operator-namespace> \
  DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag \
  DEFAULT_AUTOTUNE_UI_IMAGE=my-registry.io/kruize/kruize-ui:custom-tag \
  DEFAULT_OPTIMIZER_IMAGE=my-registry.io/kruize/kruize-optimizer:custom-tag
```

**Installed from OperatorHub/OLM** — patch the Subscription, not the CSV, which OLM
reconciles back:

`spec.config.env` is an atomic list: a merge patch **replaces it wholesale**, dropping
anything already there (`FINALIZER_TIMEOUT_SECONDS`, proxy variables, and so on), and
two people patching at once silently overwrite each other. Check what is set first:

```sh
oc -n <operator-namespace> get subscription <subscription-name> -o jsonpath='{.spec.config.env}'
```

**If that prints nothing**, there is nothing to preserve — create the block:

```sh
oc -n <operator-namespace> patch subscription <subscription-name> --type merge -p '{
  "spec":{"config":{"env":[
    {"name":"DEFAULT_AUTOTUNE_IMAGE","value":"my-registry.io/kruize/autotune_operator:custom-tag"},
    {"name":"DEFAULT_AUTOTUNE_UI_IMAGE","value":"my-registry.io/kruize/kruize-ui:custom-tag"},
    {"name":"DEFAULT_OPTIMIZER_IMAGE","value":"my-registry.io/kruize/kruize-optimizer:custom-tag"}]}}}'
```

**If it already has entries**, append instead of replacing. A JSON patch adds to the
existing list, and `oc edit` additionally fails on a conflicting concurrent write
rather than clobbering it:

```sh
oc -n <operator-namespace> patch subscription <subscription-name> --type json -p '[
  {"op":"add","path":"/spec/config/env/-","value":{"name":"DEFAULT_AUTOTUNE_IMAGE","value":"my-registry.io/kruize/autotune_operator:custom-tag"}},
  {"op":"add","path":"/spec/config/env/-","value":{"name":"DEFAULT_AUTOTUNE_UI_IMAGE","value":"my-registry.io/kruize/kruize-ui:custom-tag"}},
  {"op":"add","path":"/spec/config/env/-","value":{"name":"DEFAULT_OPTIMIZER_IMAGE","value":"my-registry.io/kruize/kruize-optimizer:custom-tag"}}]'
```

```sh
oc -n <operator-namespace> edit subscription <subscription-name>   # safest
```

A variable that is already in the list must be edited in place — appending a second
entry with the same name is not an error, but the last one wins, which makes the
Subscription confusing to read. Verify after either route:

```sh
oc -n <operator-namespace> get subscription <subscription-name> -o jsonpath='{.spec.config.env}'
```

**Running locally with `make run`** — plain shell environment:

```sh
DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag make run OVERLAY=local
```

The values are read when the operator builds the operand resources, so the manager pod
must restart first (`kubectl set env` and the Subscription patch both trigger a rollout).
Wait for it to finish before creating or re-applying a Kruize resource — an old manager
pod still serving during the rollout would build operands with the previous image, and
nothing updates them afterwards:

```sh
kubectl rollout status deployment/kruize-operator-controller-manager -n <operator-namespace>
```

Existing Kruize workloads are never modified in place — see
[Upgrade note](deployment.md#upgrade-note) for the delete-and-re-apply step.

For images in a private registry, link the pull secret to the operand service account:
`oc secrets link kruize-sa <secret> --for=pull`.

## Finalizer timeout

The `FINALIZER_TIMEOUT_SECONDS` environment variable controls how long the operator waits
for resource cleanup operations during CR deletion. This prevents the controller from
hanging indefinitely due to network issues or API server problems.

Like the image variables, it is read from the operator's own environment, so set it on
the deployment (exporting it in your shell before `make deploy` has no effect — kustomize
does not read the shell):

```sh
# Set a custom timeout of 60 seconds for finalizer operations
kubectl set env deployment/kruize-operator-controller-manager -n <operator-namespace> \
  FINALIZER_TIMEOUT_SECONDS=60
```

Add it to the `env:` block in [`config/manager/manager.yaml`](../config/manager/manager.yaml)
to bake it into every deploy, or to the Subscription's `spec.config.env` for an
OperatorHub/OLM install.

**What finalization actually deletes:** nothing, as of this release. The operator
creates no cluster-scoped objects — operand RBAC is installed statically and
storage is provisioned by the cluster — and every namespaced object it creates
carries an owner reference, so Kubernetes garbage-collects them when the Kruize
resource goes. The finalizer remains only to release the resource cleanly.

The database **PersistentVolumeClaim is the exception**: it is deliberately left
unowned, so deleting the Kruize resource does not delete the claim and a
StorageClass with the usual `Delete` reclaim policy cannot destroy the database
with it. Remove it by hand when you mean to discard the data:
`kubectl -n <namespace> delete pvc kruize-db-pv-claim`. See
[Storage](deployment.md#storage).

**When to adjust the timeout:** the default 30s is ample now that finalization
deletes nothing. Raise it only if API server latency makes the release itself
time out; a timed-out cleanup is retried on the next reconcile, so the resource
is not left stuck.
