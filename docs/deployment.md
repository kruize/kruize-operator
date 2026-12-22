# Deployment

Back to the [README](../README.md). For the short version, see
[Quick start](../README.md#quick-start).

The operator uses Kustomize overlays to manage platform-specific configurations:

- **OpenShift** (default): Deploys to `openshift-tuning` namespace
- **Local (Minikube/KIND)**: Deploys to `monitoring` namespace

| Platform | Command | Namespace |
|----------|---------|-----------|
| OpenShift | `make deploy-openshift IMG=<registry>/kruize-operator:tag` | `openshift-tuning` |
| Minikube | `make deploy-minikube IMG=<registry>/kruize-operator:tag` | `monitoring` |
| KIND | `make deploy-kind IMG=<registry>/kruize-operator:tag` | `monitoring` |

> **Note**: `IMG` is optional. If not specified, the default image from the Makefile is used.

> **Alternative**: Use `make deploy OVERLAY=<openshift\|local> IMG=<registry>/kruize-operator:tag`

Before applying [`config/samples/v1alpha1_kruize.yaml`](../config/samples/v1alpha1_kruize.yaml)
on Minikube/KIND:

- Set `cluster_type: "minikube"` or `cluster_type: "kind"`
- Set `namespace: "monitoring"` (instead of `"openshift-tuning"`)

**For detailed deployment options, overlay configurations, and advanced usage**, see
[config/overlays/README.md](../config/overlays/README.md).

**NOTE**: If you encounter RBAC errors, you may need to grant yourself cluster-admin
privileges or be logged in as admin.

## Namespace requirement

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

## Storage

The operator creates the Kruize database **PersistentVolumeClaim** and nothing else:
no PersistentVolume and no StorageClass. The cluster's default StorageClass
provisions the volume, so the cluster needs one — name a different class with
`spec.persistentVolumeClaim.storageClassName`, and set the size with
`spec.persistentVolumeClaim.resources.requests.storage` (default `1Gi`).

`spec.persistentVolumeClaim.resources.requests.storage` takes any positive
Kubernetes quantity — the CRD rejects malformed, zero and negative sizes at
admission, but not large ones, since how large a Kruize database may grow is a
cluster decision. The cluster provisions whatever the claim asks for, so on a
cluster where anyone other than a cluster-admin can edit Kruize resources, bound
it with a quota in the operator's namespace:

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

## Upgrade note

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
[Running custom operand images](configuration.md#running-custom-operand-images).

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

## Uninstalling

1. Delete the Kruize instance (CR):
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

For more undeployment options, see [config/overlays/README.md](../config/overlays/README.md).
