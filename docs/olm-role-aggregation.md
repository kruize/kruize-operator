# OLM role aggregation (CVE-2026-133354 / [RHSB-2026-022](https://access.redhat.com/security/vulnerabilities/RHSB-2026-022))

Back to the [README](../README.md).

## What the problem is

On OLMv0, installing any operator makes Operator Lifecycle Manager (OLM) generate
aggregated `admin`, `edit` and `view` ClusterRoles for every
CustomResourceDefinition (CRD) the operator owns, and wire them into the cluster's
built-in `admin`, `edit` and `view` roles.

The result: installing Kruize operator silently gives anyone holding `edit` or `admin`
in **any** namespace the ability to create and modify `kruizes.kruize.io` resources
there. No administrator granted them Kruize access, and nothing in the cluster shows
that they have it.

That matters because creating a Kruize resource normally makes the operator deploy
workloads, and those workloads run with cluster-wide permissions.

## Mitigations in Kruize operator

Kruize operator cannot switch the behaviour off. OLMv0 generates the aggregation itself,
from the `customresourcedefinitions.owned` list in the operator's
ClusterServiceVersion (CSV), and gives operators no way to opt out.

Recent fixes therefore make the unwanted permissions worthless. Someone can still
create a Kruize resource in their own namespace, but it no longer does anything for
them:

| Change | Effect |
| :--- | :--- |
| Kruize is only reconciled in the operator's own namespace | A Kruize resource created anywhere else is ignored. See [Namespace requirement](deployment.md#namespace-requirement) |
| The images are fixed by the operator | Whoever creates the resource cannot choose what runs as `kruize-sa` |
| RBAC ships as static bundle manifests | The operator creates no ClusterRoles or ClusterRoleBindings at runtime |
| The operator creates no cluster-scoped storage | No PersistentVolume or StorageClass comes from a resource field |

## Cluster-level remediation: disable role aggregation

Check whether it is already disabled. New OpenShift 5.1+ clusters ship with it off:

```sh
kubectl get olmconfig cluster -o jsonpath='{.spec.features.roleAggregation}{"\n"}'
```

To disable it:

```sh
kubectl patch olmconfig cluster --type=merge \
  -p '{"spec":{"features":{"roleAggregation":{"disable":true}}}}'
```

Kruize needs nothing else. Its resource lives in the operator's own namespace, where
a cluster admin manages it, and a Kruize resource anywhere else is ignored.

> **Note**: this setting is cluster-wide and applies to every operator installed by
> OLMv0. Other operators may have users who reach their CRDs through the default
> `admin`, `edit` or `view` roles, and those users lose that access when OLM next
> reconciles. Audit and re-grant before disabling, not after. To exempt one of those
> APIs, list it under `spec.features.roleAggregation.enableAPIs`. Kruize does not
> need exempting.

## Exceptions

- Upgrading OpenShift does not change the setting. A cluster with aggregation enabled
  still has it enabled afterwards.
- ROSA and OSD do not expose `OLMConfig`. On those clusters, rely on the operator-side
  changes in the table above and avoid granting `edit` or `admin` more widely than you
  mean to.
- OLMv1 does not aggregate roles at all, so this is a transitional problem for OLMv0
  installs.
