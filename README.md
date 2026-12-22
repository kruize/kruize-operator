# kruize-operator

A Kubernetes Operator to automate deployment of [Kruize Autotune](https://github.com/kruize/autotune), a resource optimization tool for Kubernetes workloads.

## Description

The Kruize operator simplifies deployment and management of Kruize on Kubernetes and OpenShift clusters. It provides a declarative way to configure and deploy Kruize components including the core Kruize service and UI through Custom Resource Definitions (CRDs).

For examples of running Kruize and the operator, see [kruize-demos](https://github.com/kruize/kruize-demos/tree/main/monitoring/local_monitoring). You can customize the YAML file (found in config/samples) to deploy with your preferred options.

## SEE ALSO

* [Kruize Autotune](https://github.com/kruize/autotune) - Main Kruize service providing resource optimization recommendations
* [kruize-ui](https://github.com/kruize/kruize-ui) - Web interface for Kruize
* [kruize-demos](https://github.com/kruize/kruize-demos) - Example deployments and demonstrations

## Getting Started

### Prerequisites

**For Deployment:**
- kubectl version v1.23.0+
- Access to a Kubernetes v1.23.0+ or OpenShift v4.12+ cluster
- [Prometheus](https://github.com/prometheus/prometheus) (for Minikube, Kind clusters)

**For Building/Development:**
- Go version v1.26.0+ (updated for security patches)
- [operator-sdk](https://github.com/operator-framework/operator-sdk) v1.42.3+ (as specified in Makefile)
- Docker version 17.03+

### Configuration

**Environment Variables:**

The operator supports the following environment variables for configuration:

| Variable | Description | Default |
|----------|-------------|---------|
| `DEFAULT_AUTOTUNE_IMAGE` | Override the default Kruize Autotune container image | Built-in default |
| `DEFAULT_AUTOTUNE_UI_IMAGE` | Override the default Kruize UI container image | Built-in default |
| `DEFAULT_OPTIMIZER_IMAGE` | Override the default Kruize Optimizer container image | Built-in default |
| `FINALIZER_TIMEOUT_SECONDS` | Timeout for finalizer cleanup operations (in seconds) | `30` |

#### Running custom operand images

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
`config/manager/manager.yaml` before deploying, or set it afterwards:

```sh
kubectl set env deployment/kruize-operator-controller-manager -n openshift-tuning \
  DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag \
  DEFAULT_AUTOTUNE_UI_IMAGE=my-registry.io/kruize/kruize-ui:custom-tag \
  DEFAULT_OPTIMIZER_IMAGE=my-registry.io/kruize/kruize-optimizer:custom-tag
```

**Installed from OperatorHub/OLM** — patch the Subscription, not the CSV, which OLM
reconciles back:

```sh
oc -n openshift-tuning patch subscription <subscription-name> --type merge -p '{
  "spec":{"config":{"env":[
    {"name":"DEFAULT_AUTOTUNE_IMAGE","value":"my-registry.io/kruize/autotune_operator:custom-tag"},
    {"name":"DEFAULT_AUTOTUNE_UI_IMAGE","value":"my-registry.io/kruize/kruize-ui:custom-tag"},
    {"name":"DEFAULT_OPTIMIZER_IMAGE","value":"my-registry.io/kruize/kruize-optimizer:custom-tag"}]}}}'
```

**Running locally with `make run`** — plain shell environment:

```sh
DEFAULT_AUTOTUNE_IMAGE=my-registry.io/kruize/autotune_operator:custom-tag make run OVERLAY=local
```

The values are read when the operator builds the operand resources, so the manager pod
must restart first (`kubectl set env` and the Subscription patch both trigger a rollout).
Existing Kruize workloads are never modified in place — see [Upgrade note](#upgrade-note)
for the delete-and-re-apply step.

For images in a private registry, link the pull secret to the operand service account:
`oc secrets link kruize-sa <secret> --for=pull`.

**Finalizer Timeout Configuration:**

The `FINALIZER_TIMEOUT_SECONDS` environment variable controls how long the operator waits for resource cleanup operations during CR deletion. This prevents the controller from hanging indefinitely due to network issues or API server problems.

Like the image variables, it is read from the operator's own environment, so set it on
the deployment (exporting it in your shell before `make deploy` has no effect — kustomize
does not read the shell):

```sh
# Set a custom timeout of 60 seconds for finalizer operations
kubectl set env deployment/kruize-operator-controller-manager -n <namespace> \
  FINALIZER_TIMEOUT_SECONDS=60
```

Add it to the `env:` block in `config/manager/manager.yaml` to bake it into every deploy,
or to the Subscription's `spec.config.env` for an OperatorHub/OLM install.

**What finalization actually deletes:** nothing, as of this release. The operator
creates no cluster-scoped objects — operand RBAC is installed statically and
storage is provisioned by the cluster — and every namespaced object it creates
carries an owner reference, so Kubernetes garbage-collects them when the Kruize
resource goes. The finalizer remains only to release the resource cleanly.

The database **PersistentVolumeClaim is the exception**: it is deliberately left
unowned, so deleting the Kruize resource does not delete the claim and a
StorageClass with the usual `Delete` reclaim policy cannot destroy the database
with it. Remove it by hand when you mean to discard the data:
`kubectl -n <namespace> delete pvc kruize-db-pv-claim`.

**When to adjust the timeout:** the default 30s is ample now that finalization
deletes nothing. Raise it only if API server latency makes the release itself
time out; a timed-out cleanup is retried on the next reconcile, so the resource
is not left stuck.

### Deployment

The operator uses Kustomize overlays to manage platform-specific configurations:
- **OpenShift** (default): Deploys to `openshift-tuning` namespace
- **Local (Minikube/KIND)**: Deploys to `monitoring` namespace

> **Important**: Kruize is deployed only into the operator's own namespace. A Kruize
> resource must be created in that namespace, and its `spec.namespace` must match.
> A resource created anywhere else is ignored, and one whose `spec.namespace` differs
> from its own namespace is rejected with a terminal error. See
> [Namespace requirement](#namespace-requirement).

**Quick Start:**

1. Build and push your image:
   ```sh
   make docker-build docker-push IMG=<some-registry>/kruize-operator:tag
   ```
**NOTE:** Ensure the image is published to a registry accessible from your cluster.

2. Install the CRDs:
   ```sh
   make install
   ```

3. Deploy the operator:

   | Platform | Command | Namespace |
   |----------|---------|-----------|
   | OpenShift | `make deploy-openshift IMG=<registry>/kruize-operator:tag` | `openshift-tuning` |
   | Minikube | `make deploy-minikube IMG=<registry>/kruize-operator:tag` | `monitoring` |
   | KIND | `make deploy-kind IMG=<registry>/kruize-operator:tag` | `monitoring` |

   > **Note**: `IMG` parameter is optional. If not specified, the default image from the Makefile will be used.
   
   > **Alternative**: Use `make deploy OVERLAY=<openshift\|local> IMG=<registry>/kruize-operator:tag`

4. Create a Kruize instance:
   ```sh
   # For OpenShift
   kubectl apply -f config/samples/v1alpha1_kruize.yaml -n openshift-tuning
   
   # For Minikube/KIND
   kubectl apply -f config/samples/v1alpha1_kruize.yaml -n monitoring
   ```
   >**NOTE**: Before applying for Minikube/KIND, update [`config/samples/v1alpha1_kruize.yaml`](config/samples/v1alpha1_kruize.yaml):
   >- Set `cluster_type: "minikube"` or `cluster_type: "kind"`
   >- Set `namespace: "monitoring"` (instead of `"openshift-tuning"`)

#### Namespace requirement

The operator manages Kruize only in the namespace it runs in, taken from the
`POD_NAMESPACE` environment variable (injected via the downward API). This keeps a
Kruize resource created by a namespace-scoped user from driving the operator.

Two rules follow, and both are enforced:

| Situation | Result |
|-----------|--------|
| Resource created in the operator's namespace with `spec.namespace` set to that same namespace | Deployed normally |
| Resource created in any other namespace | Ignored; an `Ignored` event is recorded on it |
| `spec.namespace` differs from the resource's own namespace | Rejected with a terminal error; an `InvalidNamespace` event is recorded |

So `spec.namespace` is no longer a free choice of where to put Kruize — it must
repeat the namespace the resource already lives in. If nothing happens after you
create a resource, check it for events:

```sh
kubectl describe kruize <name> -n <namespace>
```

#### Storage

The operator creates the Kruize database **PersistentVolumeClaim** and nothing else:
no PersistentVolume and no StorageClass. The cluster's default StorageClass
provisions the volume, so the cluster needs one — name a different class with
`spec.persistentVolumeClaim.storageClassName`, and set the size with
`spec.persistentVolumeClaim.resources.requests.storage` (default `1Gi`).

`spec.persistentVolumeClaim.resources.requests.storage` takes any positive
Kubernetes quantity — the CRD rejects malformed, zero and negative sizes at
admission, but not large ones, since how large a Kruize database may grow is a
cluster decision. The cluster provisions
whatever the claim asks for, so on a cluster where anyone other than a
cluster-admin can edit Kruize resources, bound it with a quota in the operator's
namespace:

```sh
kubectl -n openshift-tuning create quota kruize-storage \
  --hard=requests.storage=50Gi,persistentvolumeclaims=2
```

A request over the quota leaves the claim Pending, which the operator reports as
`PersistentVolumeClaimPending` on the resource.

Where the volume is mounted is not configurable. Both platforms run the same
postgres image, so the operator mounts the claim at `/var/lib/postgresql/data` and
points `PGDATA` at `/var/lib/postgresql/data/pgdata` inside it. The database pod
therefore needs no `volumes` or `volumeMounts` in the resource, and
`spec.kruize-db` no longer accepts them.

**The claim is fixed at creation.** It is created once, never reconciled, and has no
owner reference, so it outlives the Kruize resource — deleting the resource cannot
destroy the database. So once the claim exists, **every** `spec.persistentVolumeClaim`
field is ignored: `storageClassName` and `accessModes` as much as the size, and a later
resource silently reuses it. To change any of them, delete the claim — on a
`Delete`-reclaim StorageClass, the default on most clusters, that destroys the database
with it:

```sh
kubectl get pv -o custom-columns=NAME:.metadata.name,RECLAIM:.spec.persistentVolumeReclaimPolicy,CLAIM:.spec.claimRef.name
```

To grow it instead, resize the claim directly. That works only where the StorageClass
sets `allowVolumeExpansion: true` (`gp3-csi` on OpenShift does; kind's `standard` does
not):

```sh
kubectl get storageclass <class> -o jsonpath='{.allowVolumeExpansion}{"\n"}'
kubectl -n openshift-tuning patch pvc kruize-db-pv-claim \
  -p '{"spec":{"resources":{"requests":{"storage":"10Gi"}}}}'
```

If the claim cannot be provisioned, the Kruize pods stay Pending and the operator
records a `PersistentVolumeClaimPending` warning on the resource:

```sh
kubectl describe kruize <name> -n <namespace>
kubectl get storageclass          # expect one marked (default)
```

On a `WaitForFirstConsumer` StorageClass — the default on OpenShift (`gp3-csi`) and
on kind (`standard`) — the claim stays Pending until the `kruize-db` pod is
scheduled. That is normal, and the operator only reports it once the pods have
failed to come up.

#### Upgrade note

**Required after upgrading: delete and re-apply every Kruize resource.** The operator
creates operands and does not modify them afterwards (the CSV declares
`capabilities: Basic Install`), so a Deployment created by an earlier release keeps the
image that release gave it — including an image chosen in the CR, which runs as
`kruize-sa` and its cluster grants. Nothing changes until the CR is replaced. To check
what a running operand is on:

```sh
kubectl -n openshift-tuning get deploy -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.template.spec.containers[*].image}{"\n"}{end}'
```

This leaves the claim behind, by design, so an install from an earlier release keeps its
old `manual`-class volume and reuses it. Remove the Kruize resource, then optionally the
claim, then re-apply:

```sh
kubectl -n openshift-tuning delete kruize <name>     # operands go with it, via owner references
```

Only to start clean on the default class, and only after checking the reclaim policy
above — on `Delete` this destroys the database. The claim cannot go before the resource:
it stays `Terminating` while any pod still mounts it.

```sh
kubectl -n openshift-tuning delete pvc kruize-db-pv-claim
```

```sh
kubectl -n openshift-tuning apply -f config/samples/v1alpha1_kruize.yaml
kubectl -n openshift-tuning get deployment kruize -o jsonpath='{.spec.template.spec.containers[0].image}'
```

The same step picks up new `DEFAULT_*_IMAGE` values; see
[Running custom operand images](#running-custom-operand-images).

An earlier release created a `manual` StorageClass and a hostPath
PersistentVolume for the database. Neither is created any more, and neither is
deleted — the operator no longer touches cluster-scoped storage at all, so the
leftovers stay until an admin removes them. Delete them by hand once nothing is
bound to them:

```sh
kubectl get pv kruize-db-pv-volume kruize-db-pv
kubectl get storageclass manual
```

`spec.persistentVolume` has been removed from the resource, and so have
`spec.kruize-db.volumes` and `spec.kruize-db.volumeMounts` — the operator mounts
the claim itself, at the path the platform's postgres image expects. What happens
to a manifest that still sets any of them depends on the client: `kubectl apply
--validate=strict` (the default for `kubectl` against a server that supports it)
rejects the unknown field, while a client that does not request strict validation
has the field silently pruned by the API server and the resource is accepted
without it. Either way the setting has no effect — check your manifests rather
than relying on an error.

Existing installs keep their bound claim; only a fresh install uses the cluster's
provisioner.

If an earlier release deployed Kruize from a resource whose namespace (or
`spec.namespace`) was not the operator's, that resource is no longer reconciled.
Delete it — its Deployments and Services are removed with it, via owner
references. Its database claim is not: the claim is unowned so that deleting a
Kruize resource never discards the data. Neither are the cluster-scoped objects
it created:

- ClusterRoles `kruize-recommendation-updater`, `kruize-edit-ko`, `instaslices-access`
- ClusterRoleBindings `kruize-recommendation-updater-crb`, `kruize-edit-ko-binding`,
  `instaslices-access-binding`, `kruize-monitoring-view`, `autotune-scc-crb`
- The `manual` StorageClass and the Kruize DB PersistentVolume

These are left alone on purpose: they have fixed names shared with a valid install,
so deleting them automatically would break the Kruize you are still running. Remove
them by hand only if you are not running Kruize anywhere on the cluster.

**For detailed deployment options, overlay configurations, and advanced usage**, see [config/overlays/README.md](config/overlays/README.md).

**NOTE**: If you encounter RBAC errors, you may need to grant yourself cluster-admin privileges or be logged in as admin.

### To Uninstall

1. Delete the Kruize instance(CR):
   ```sh
   # For OpenShift
   kubectl delete -f config/samples/v1alpha1_kruize.yaml -n openshift-tuning
   
   # For Minikube/KIND
   kubectl delete -f config/samples/v1alpha1_kruize.yaml -n monitoring
   ```

2. Undeploy the controller:
   ```sh
   make undeploy-openshift  # For OpenShift
   make undeploy-minikube   # For Minikube
   make undeploy-kind       # For KIND
   ```

3. Delete the CRDs:
   ```sh
   make uninstall
   ```

For more undeployment options, see [config/overlays/README.md](config/overlays/README.md).

## BUILDING

See [Prerequisites](#prerequisites) section above for required tools and versions.

**Instructions**

`make generate manifests` will trigger code/YAML generation and compile the operator controller manager.

`make docker-build IMG=<registry>/kruize-operator:tag` will build an OCI image. If `IMG` is not specified, the default image from the Makefile will be used.

`make bundle` will create an OLM bundle in the `bundle/` directory. `make bundle-build` will create an OCI image of this bundle.

`make catalog-build` will build an OCI image of the operator catalog.

**Automated Build and Push Script:**

For a streamlined build and push workflow with prerequisite checks and version management, use the provided script:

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

For more details, see [`scripts/operator_build_and_push.sh`](scripts/operator_build_and_push.sh).

## DEVELOPMENT

Run the operator locally:
```sh
make run
```
This runs the controller manager as a process on your local machine. Note that it will not have access to certain in-cluster resources.

## TESTING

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
This requires a Kubernetes or OpenShift cluster. Recommended: Minikube, KIND, or OpenShift.

**For detailed testing documentation**, see:
- [Operator Tests Documentation](test/Operator_tests.md)

## Contributing

We welcome your contributions! See [CONTRIBUTING.md](./CONTRIBUTING.md) for more details.

Join the [Kruize Slack](http://kruizeworkspace.slack.com/) to connect with the community, ask questions, and collaborate! 

or Scan the QR Code
![Slack QR code](docs/images/kruize_slack_QR.jpeg)

## License

Apache License 2.0, see [LICENSE](/LICENSE).

