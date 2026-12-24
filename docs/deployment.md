# Deployment

Back to the [README](../README.md). For the short version, see
[Quick start](../README.md#quick-start).

The operator uses Kustomize overlays for platform-specific configuration.

| Platform | Command | Namespace |
|----------|---------|-----------|
| OpenShift | `make deploy-openshift IMG=<registry>/kruize-operator:tag` | `openshift-tuning` |
| Minikube | `make deploy-minikube IMG=<registry>/kruize-operator:tag` | `monitoring` |
| KIND | `make deploy-kind IMG=<registry>/kruize-operator:tag` | `monitoring` |

`IMG` is optional; without it the Makefile's default image is used. You can also run
`make deploy OVERLAY=<openshift|local> IMG=<registry>/kruize-operator:tag`.

Before applying [`config/samples/v1alpha1_kruize.yaml`](../config/samples/v1alpha1_kruize.yaml)
on Minikube or KIND, set `cluster_type` to `"minikube"` or `"kind"` and `namespace` to
`"monitoring"`.

If you hit RBAC errors, log in as an admin or grant yourself cluster-admin.

For overlay configuration and advanced usage, see
[config/overlays/README.md](../config/overlays/README.md).

## Namespace requirement

The operator only manages Kruize in its own namespace. This stops a user with access
to one namespace from driving the operator from there.

| Situation | Result |
|-----------|--------|
| Resource in the operator's namespace, `spec.namespace` set to that namespace | Deployed |
| Resource in any other namespace | Ignored, with an `Ignored` event on the resource |
| `spec.namespace` does not match the resource's namespace | Rejected, with an `InvalidNamespace` event |

So `spec.namespace` is not a choice of where to put Kruize. It has to repeat the
namespace the resource is already in. If nothing happens after you create a resource,
check its events:

```sh
kubectl describe kruize <name> -n <namespace>
```

### Installing from OperatorHub

OperatorHub installs Kruize into `openshift-tuning`, and that is the namespace to
keep. The console does let you pick another one, but the bundle's ClusterRoleBindings
are built for `openshift-tuning`, so Kruize would start without the permissions it
needs. The install still succeeds, so the first sign is the Kruize pods failing with
permission errors. If that happens, reinstall into `openshift-tuning`.

To run Kruize in a different namespace, deploy with the make targets instead.
`make deploy-minikube` and `make deploy-kind` use `monitoring`. For any other
namespace, set it in the `namespace:` field of
[`config/overlays/openshift/kustomization.yaml`](../config/overlays/openshift/kustomization.yaml)
and run `make deploy-openshift`.

## Storage

The operator creates one PersistentVolumeClaim, `kruize-db-pv-claim`, for the Kruize
database. It does not create a PersistentVolume or a StorageClass, so the cluster
needs a default StorageClass to provision the volume.

Two fields control the claim:

- `spec.persistentVolumeClaim.storageClassName` picks a class other than the default.
- `spec.persistentVolumeClaim.resources.requests.storage` sets the size, default
  `1Gi`. The CRD rejects malformed, zero and negative values, but not large ones. To
  cap it, use a quota in the operator's namespace:

  ```sh
  kubectl -n openshift-tuning create quota kruize-storage \
    --hard=requests.storage=50Gi,persistentvolumeclaims=2
  ```

The mount path is fixed at `/var/lib/postgresql/data` and cannot be changed.

### The PersistentVolumeClaim is fixed once created

The claim is created once and never reconciled. It has no owner reference, so it
outlives the Kruize resource and deleting the resource cannot destroy the database.

Once it exists, every `spec.persistentVolumeClaim` field is ignored, including
`storageClassName` and `accessModes`. A new Kruize resource reuses the existing claim.

To change a field, delete `kruize-db-pv-claim`. Check the reclaim policy first. On
`Delete`, which is the default on most clusters, deleting the claim destroys the
database:

```sh
kubectl get pv -o custom-columns=NAME:.metadata.name,RECLAIM:.spec.persistentVolumeReclaimPolicy,CLAIM:.spec.claimRef.name
```

To grow the volume, resize the claim instead. This needs a StorageClass with
`allowVolumeExpansion: true`. `gp3-csi` on OpenShift has it; kind's `standard` does
not:

```sh
kubectl get storageclass <class> -o jsonpath='{.allowVolumeExpansion}{"\n"}'
kubectl -n openshift-tuning patch pvc kruize-db-pv-claim \
  -p '{"spec":{"resources":{"requests":{"storage":"10Gi"}}}}'
```

### If the PersistentVolumeClaim stays Pending

The pods stay Pending and the operator records a `PersistentVolumeClaimPending`
warning on the resource:

```sh
kubectl describe kruize <name> -n <namespace>
kubectl get storageclass          # one should be marked (default)
```

The usual causes are a missing default StorageClass or a request over quota. Set a
default StorageClass, or raise the quota, then delete the claim and re-apply the
Kruize resource.

## Upgrading

Delete and re-apply every Kruize resource after an upgrade. The operator creates
the Kruize workloads but never modifies them, so nothing changes until the resource
is replaced.

```sh
# 1. check which images are running now
kubectl -n openshift-tuning get deploy -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.template.spec.containers[*].image}{"\n"}{end}'

# 2. delete the resource; the workloads go with it, the database claim stays
kubectl -n openshift-tuning delete kruize <name>

# 3. re-apply and confirm the new image
kubectl -n openshift-tuning apply -f config/samples/v1alpha1_kruize.yaml
kubectl -n openshift-tuning get deployment kruize -o jsonpath='{.spec.template.spec.containers[0].image}'
```

The same steps pick up new `DEFAULT_*_IMAGE` values. See
[Running custom Kruize images](configuration.md#running-custom-kruize-images).

### Upgrading from 0.0.8 or earlier

These apply only on the first upgrade past 0.0.8.

Delete the Kruize resource **before** upgrading the operator, then re-apply
afterwards. The 0.0.8 finalizer cleans up the `manual` StorageClass and the hostPath
PersistentVolume it created. After the upgrade nothing does, and you have to remove
them yourself once nothing is bound to them:

```sh
kubectl get storageclass manual
kubectl get pv kruize-db-pv-volume kruize-db-pv
```

Also worth knowing:

- The old claim is reused, so the install keeps its `manual`-class volume. To move to
  the default class, delete `kruize-db-pv-claim` between steps 2 and 3 above. On a
  `Delete`-reclaim class this destroys the database.
- These CR fields no longer exist: `spec.persistentVolume`,
  `spec.kruize-db.volumes`, `spec.kruize-db.volumeMounts`, `spec.autotune_image`,
  `spec.autotune_ui_image`, `spec.optimizer_image`. A manifest that still sets one is
  either rejected or silently pruned, so check your manifests.
- A Kruize resource outside the operator's namespace is no longer reconciled. Delete
  it. Its Deployments and Services go with it; its database claim does not.

## Uninstalling

1. Delete the Kruize resource:
   ```sh
   kubectl delete -f config/samples/v1alpha1_kruize.yaml -n openshift-tuning   # OpenShift
   kubectl delete -f config/samples/v1alpha1_kruize.yaml -n monitoring         # Minikube/KIND
   ```

2. Undeploy the controller:
   ```sh
   make undeploy-openshift   # OpenShift
   make undeploy-minikube    # Minikube
   make undeploy-kind        # KIND
   ```

3. Delete the CRDs:
   ```sh
   make uninstall
   ```

For more options, see [config/overlays/README.md](../config/overlays/README.md).
