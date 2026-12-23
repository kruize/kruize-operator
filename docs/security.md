# Security

Back to the [README](../README.md).

## OLM role aggregation (CVE-2026-133354 / [RHSB-2026-022](https://access.redhat.com/security/vulnerabilities/RHSB-2026-022))

On OLMv0, installing any operator makes OLM generate aggregated `admin`, `edit` and
`view` ClusterRoles for every CRD the operator owns, and wire them into the default
`admin`/`edit` cluster roles. For this operator that means **anyone holding `edit` or
`admin` in any namespace can create and modify `kruizes.kruize.io` resources there**,
without an administrator ever granting Kruize access.

**The operator cannot turn this off.** OLMv0 generates the aggregation itself from the
CSV's `customresourcedefinitions.owned`, and offers no per-operator opt-out. What the
operator *can* do is make those rights inert, which recent releases have done:

| Change | Effect |
| :--- | :--- |
| Reconciliation is restricted to the operator's own namespace | A Kruize resource created in a tenant namespace is ignored — see [Namespace requirement](deployment.md#namespace-requirement) |
| Operand images are fixed by the operator | A resource author cannot choose what runs under `kruize-sa` and its cluster grants |
| Operand RBAC ships as static bundle manifests | The operator no longer creates ClusterRoles or ClusterRoleBindings at reconcile time |
| The operator no longer creates cluster-scoped storage | No PersistentVolume or StorageClass is created from resource fields |

Together these mean a tenant who can create a Kruize resource gains nothing from it.

## Disabling aggregation cluster-wide

The actual remediation is a cluster-admin action and applies to **all** OLMv0 operators,
not just this one. **New OpenShift 5.1+ clusters ship with it already disabled** — check
before changing anything:

```sh
kubectl get olmconfig cluster -o jsonpath='{.spec.features.roleAggregation}{"\n"}'
```

```yaml
apiVersion: operators.coreos.com/v1
kind: OLMConfig
metadata:
  name: cluster
spec:
  features:
    roleAggregation:
      disable: true
      # optional: keep aggregation for APIs that still need it
      enableAPIs:
        - some.other.group/v1
```

```sh
kubectl patch olmconfig cluster --type=merge \
  -p '{"spec":{"features":{"roleAggregation":{"disable":true}}}}'
```

`enableAPIs` is the escape hatch for a cluster that cannot disable aggregation
wholesale: APIs listed there stay aggregated even under `disable: true`. Use it for the
operators your users actually reach through the default roles, rather than leaving
aggregation on for everything. `kruizes.kruize.io` does not belong on that list — the
mitigations above make the aggregated rights inert.

Before applying it:

- **Audit your bindings first.** OLM strips the aggregated permissions on its next
  reconciliation, so any user or workload that reached a CRD *through* the default
  `admin`, `edit` or `view` roles loses that access — `admin` bindings as much as
  `edit` ones. List all three:

  ```sh
  kubectl get clusterrolebindings,rolebindings -A \
    -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,ROLE:.roleRef.name \
    | grep -E ' (admin|edit|view)$'
  ```

  **Grant what is still needed explicitly before you disable aggregation**, not after:
  between the patch and the replacement bindings, every subject in that list has lost
  its Kruize access. OLM stops generating the aggregated CRD roles once aggregation is
  off, so create your own and bind it where it is needed:

  ```sh
  kubectl create clusterrole kruize-crd-edit \
    --verb=get,list,watch,create,update,patch,delete --resource=kruizes.kruize.io
  kubectl -n <namespace> create rolebinding kruize-crd-edit \
    --clusterrole=kruize-crd-edit --user=<user>
  ```

  Only the operator's own namespace matters in practice — a Kruize resource elsewhere
  is ignored (see the table above) — so this is usually a handful of bindings, not one
  per tenant namespace.

- **Upgrading OpenShift does not apply it.** Clusters that already have aggregation
  enabled keep it after an upgrade; the setting must be changed explicitly.
- **Unavailable on ROSA and OSD.** Managed clusters do not expose `OLMConfig`. There,
  rely on the operator-side mitigations above and on not granting `edit`/`admin` more
  widely than intended.
- **OLMv1 is not affected** and does not aggregate roles, so this is a transitional
  step for OLMv0 installs.
