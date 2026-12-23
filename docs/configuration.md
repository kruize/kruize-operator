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

The CR has no image fields: the operand runs as `kruize-sa` with cluster-wide grants,
so its image is a cluster-admin choice. (`spec.autotune_image`,
`spec.autotune_ui_image` and `spec.optimizer_image` were removed — a CR still setting
one is rejected or silently pruned, depending on the client.)

Set the three variables on the **operator deployment**, in the namespace the
**operator** runs in — `openshift-tuning`, or `monitoring` for the `local` overlay.
The wrong namespace silently leaves the defaults in place.

**`make deploy`** — the `env:` block in
[`config/manager/manager.yaml`](../config/manager/manager.yaml) before deploying, or
afterwards:

```sh
kubectl set env deployment/kruize-operator-controller-manager -n <operator-namespace> \
  DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag \
  DEFAULT_AUTOTUNE_UI_IMAGE=my-registry.io/kruize/kruize-ui:custom-tag \
  DEFAULT_OPTIMIZER_IMAGE=my-registry.io/kruize/kruize-optimizer:custom-tag
```

**OperatorHub/OLM** — patch the Subscription, not the CSV, which OLM reconciles back.
`spec.config.env` is atomic: a merge patch **replaces the whole list**, dropping
`FINALIZER_TIMEOUT_SECONDS`, proxy variables and anything another actor set. Check
first, and again afterwards:

```sh
oc -n <operator-namespace> get subscription <subscription-name> -o jsonpath='{.spec.config.env}'
```

- **Empty** — nothing to preserve, so a merge patch is safe:

  ```sh
  oc -n <operator-namespace> patch subscription <subscription-name> --type merge -p '{
    "spec":{"config":{"env":[
      {"name":"DEFAULT_AUTOTUNE_IMAGE","value":"my-registry.io/kruize/autotune_operator:custom-tag"},
      {"name":"DEFAULT_AUTOTUNE_UI_IMAGE","value":"my-registry.io/kruize/kruize-ui:custom-tag"},
      {"name":"DEFAULT_OPTIMIZER_IMAGE","value":"my-registry.io/kruize/kruize-optimizer:custom-tag"}]}}}'
  ```

- **Not empty** — `oc edit subscription <name>`, which fails on a concurrent write
  instead of clobbering it, or append each variable with a JSON patch:

  ```sh
  oc -n <operator-namespace> patch subscription <subscription-name> --type json -p '[
    {"op":"add","path":"/spec/config/env/-","value":{"name":"DEFAULT_AUTOTUNE_IMAGE","value":"my-registry.io/kruize/autotune_operator:custom-tag"}}]'
  ```

  A name already in the list must be edited in place — a duplicate is not an error,
  but the last entry wins.

**`make run`** — shell environment:

```sh
DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag make run OVERLAY=local
```

The values are read when the operator builds operands, so **wait for the manager
rollout** before creating or re-applying a Kruize resource — an old pod still serving
would build operands with the previous image, and nothing updates them afterwards
([Upgrade note](deployment.md#upgrade-note)):

```sh
kubectl rollout status deployment/kruize-operator-controller-manager -n <operator-namespace>
```

For a private registry, link the pull secret to the operand service account:
`oc secrets link kruize-sa <secret> --for=pull`.

## Finalizer timeout

`FINALIZER_TIMEOUT_SECONDS` (default `30`) bounds how long the operator spends
cleaning up on resource deletion. **You almost certainly do not need it.**

- **Finalization deletes nothing.** Every object the operator creates is namespaced
  and carries an owner reference, so Kubernetes garbage-collects it; the finalizer
  only releases the resource. Raise the timeout only if API server latency makes that
  release time out — and a timed-out cleanup is retried on the next reconcile, so the
  resource is never stuck.
- **The database claim is the exception**, deliberately unowned so deletion cannot
  discard the data. Remove it by hand:
  `kubectl -n <namespace> delete pvc kruize-db-pv-claim` ([Storage](deployment.md#storage)).

Set it on the operator deployment, like the image variables — the shell environment is
not read:

```sh
kubectl set env deployment/kruize-operator-controller-manager -n <operator-namespace> \
  FINALIZER_TIMEOUT_SECONDS=60
```

To make it permanent: the `env:` block in
[`config/manager/manager.yaml`](../config/manager/manager.yaml), or the Subscription's
`spec.config.env` for an OLM install (same caveats as
[above](#running-custom-operand-images)).
