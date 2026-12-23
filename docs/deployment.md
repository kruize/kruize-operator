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

### The operator's own namespace is pinned

Operand RBAC ships as static bundle manifests, and their ClusterRoleBindings name
`kruize-sa` in a fixed namespace — `openshift-tuning`, the CSV's
`operatorframework.io/suggested-namespace`. That is a suggestion, not a constraint:
**an OLM install into any other namespace leaves `kruize-sa` without its cluster
grants**, with no error at install time. Accept the suggested namespace, or rebind
afterwards:

```sh
kubectl get clusterrolebinding kruize-recommendation-updater-crb \
  -o jsonpath='{.subjects[0].namespace}{"\n"}'   # must equal the operator's namespace
```

For a kustomize install this is handled per overlay
(`config/rbac-kruize/{openshift,kubernetes}`); a custom overlay must repoint the
subject namespace too.

## Storage

The operator creates the database **PersistentVolumeClaim** and nothing else — no
PersistentVolume, no StorageClass. **The cluster needs a default StorageClass.**

- **`spec.persistentVolumeClaim.storageClassName`** — a class other than the default.
- **`spec.persistentVolumeClaim.resources.requests.storage`** — size, default `1Gi`.
  Any positive Kubernetes quantity; the CRD rejects malformed, zero and negative
  values at admission, but not large ones — the ceiling is cluster policy:

  ```sh
  kubectl -n openshift-tuning create quota kruize-storage \
    --hard=requests.storage=50Gi,persistentvolumeclaims=2
  ```

- **The mount path is not configurable** — `/var/lib/postgresql/data`, with `PGDATA`
  at `pgdata` inside it. `spec.kruize-db` no longer accepts `volumes` or
  `volumeMounts`.

### The claim is fixed at creation

Created once, never reconciled, and unowned, so it outlives the Kruize resource —
deleting the resource cannot destroy the database.

- **Every `spec.persistentVolumeClaim` field is ignored once the claim exists** —
  `storageClassName` and `accessModes` as much as the size. A later resource silently
  reuses the claim.
- **To change any field, delete the claim.** Check the reclaim policy first — on
  `Delete`, the default on most clusters, this destroys the database:

  ```sh
  kubectl get pv -o custom-columns=NAME:.metadata.name,RECLAIM:.spec.persistentVolumeReclaimPolicy,CLAIM:.spec.claimRef.name
  ```

- **To grow it, resize the claim instead.** Needs `allowVolumeExpansion: true`
  (`gp3-csi` on OpenShift has it; kind's `standard` does not):

  ```sh
  kubectl get storageclass <class> -o jsonpath='{.allowVolumeExpansion}{"\n"}'
  kubectl -n openshift-tuning patch pvc kruize-db-pv-claim \
    -p '{"spec":{"resources":{"requests":{"storage":"10Gi"}}}}'
  ```

### Claim stays Pending

The pods stay Pending and the operator records a `PersistentVolumeClaimPending`
warning on the resource:

```sh
kubectl describe kruize <name> -n <namespace>
kubectl get storageclass          # expect one marked (default)
```

Usual causes: no default StorageClass, or a request over quota. On a
`WaitForFirstConsumer` class — the default on both OpenShift (`gp3-csi`) and kind
(`standard`) — Pending until the `kruize-db` pod is scheduled is normal.

## Upgrade note

**Required after upgrading: delete and re-apply every Kruize resource.** The operator
creates operands and never modifies them (the CSV declares `capabilities: Basic
Install`), so nothing changes until the resource is replaced.

```sh
# 1. what the operands are on now
kubectl -n openshift-tuning get deploy -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.template.spec.containers[*].image}{"\n"}{end}'

# 2. delete — operands go with it, via owner references; the claim stays
kubectl -n openshift-tuning delete kruize <name>

# 3. re-apply and confirm the new image
kubectl -n openshift-tuning apply -f config/samples/v1alpha1_kruize.yaml
kubectl -n openshift-tuning get deployment kruize -o jsonpath='{.spec.template.spec.containers[0].image}'
```

This also picks up new `DEFAULT_*_IMAGE` values — see
[Running custom operand images](configuration.md#running-custom-operand-images).

### One-time migration from 0.0.8 or earlier

Only on the first upgrade past 0.0.8. Later upgrades need the steps above and nothing
on this list.

**Delete the Kruize resource before upgrading the operator**, then re-apply after.
0.0.8's finalizer deletes the cluster-scoped objects it created; after the upgrade
nothing does, and they are left behind:

```sh
kubectl get storageclass manual
kubectl get pv kruize-db-pv-volume kruize-db-pv
kubectl get clusterrole kruize-recommendation-updater kruize-edit-ko instaslices-access
kubectl get clusterrolebinding kruize-recommendation-updater-crb kruize-edit-ko-binding \
  instaslices-access-binding kruize-monitoring-view autotune-scc-crb
```

Only the first two need removing by hand, and only once nothing is bound to them. The
ClusterRoles and ClusterRoleBindings now ship in the bundle under those same names, so
OLM re-creates them — leave them alone unless Kruize runs nowhere on the cluster.

- **Removed CR fields:** `spec.persistentVolume`, `spec.kruize-db.volumes`,
  `.volumeMounts`, `spec.autotune_image`, `spec.autotune_ui_image`,
  `spec.optimizer_image`. A manifest still setting one is rejected or silently
  pruned — either way it has no effect, so check your manifests.
- **The old claim is reused**, so the install keeps its `manual`-class volume. To
  move to the default class, `delete pvc kruize-db-pv-claim` between steps 2 and 3 —
  **on a `Delete`-reclaim class this destroys the database** ([Storage](#storage)).
  It stays `Terminating` until no pod mounts it.
- **A resource outside the operator's namespace is no longer reconciled.** Delete it;
  its Deployments and Services go with it. Its database claim does not — the claim is
  unowned so data is never discarded.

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
