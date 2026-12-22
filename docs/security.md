# Security

Back to the [README](../README.md).

## OLM role aggregation (CVE-2026-133354 / RHSB-2026-022)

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
not just this one:

```yaml
apiVersion: operators.coreos.com/v1
kind: OLMConfig
metadata:
  name: cluster
spec:
  features:
    roleAggregation:
      disable: true
```

```sh
kubectl patch olmconfig cluster --type=merge \
  -p '{"spec":{"features":{"roleAggregation":{"disable":true}}}}'
```

Before applying it:

- **Audit your bindings first.** OLM strips the aggregated permissions on its next
  reconciliation, so any user or workload that reached a CRD *through* the default
  `admin`/`edit` roles loses that access. Grant what is still needed explicitly first:

  ```sh
  kubectl get clusterrolebindings,rolebindings -A \
    -o jsonpath='{range .items[?(@.roleRef.name=="edit")]}{.metadata.namespace}{"\t"}{.metadata.name}{"\n"}{end}'
  ```

- **Upgrading OpenShift does not apply it.** Clusters that already have aggregation
  enabled keep it after an upgrade; the setting must be changed explicitly.
- **Unavailable on ROSA and OSD.** Managed clusters do not expose `OLMConfig`. There,
  rely on the operator-side mitigations above and on not granting `edit`/`admin` more
  widely than intended.
- **OLMv1 is not affected** and does not aggregate roles, so this is a transitional
  step for OLMv0 installs.
