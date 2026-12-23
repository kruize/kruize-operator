# kruize-operator

A Kubernetes Operator to automate deployment of [Kruize Autotune](https://github.com/kruize/autotune), a resource optimization tool for Kubernetes workloads.

## Description

The Kruize operator simplifies deployment and management of Kruize on Kubernetes and OpenShift clusters. It provides a declarative way to configure and deploy Kruize components including the core Kruize service and UI through Custom Resource Definitions (CRDs).

For examples of running Kruize and the operator, see [kruize-demos](https://github.com/kruize/kruize-demos/tree/main/monitoring/local_monitoring). You can customize the YAML file (found in config/samples) to deploy with your preferred options.

## Documentation

| Guide | Contents |
|-------|----------|
| [Deployment](docs/deployment.md) | Platform overlays, namespace requirement, storage, upgrade note, uninstalling |
| [Configuration](docs/configuration.md) | Environment variables, custom Kruize images, finalizer timeout |
| [OLM role aggregation](docs/olm-role-aggregation.md) | CVE-2026-133354 / RHSB-2026-022, its mitigations and how to disable aggregation |
| [Building and development](docs/development.md) | Building images and bundles, running locally, tests |
| [Overlays](config/overlays/README.md) | Advanced kustomize overlay configuration |
| [Operator tests](test/Operator_tests.md) | Detailed testing documentation |
| [Contributing](CONTRIBUTING.md) | Contribution workflow and commit conventions |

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
- A default StorageClass. The operator creates only the database
  PersistentVolumeClaim; the cluster provisions the volume. See
  [Storage](docs/deployment.md#storage).

**For Building/Development** (not needed to deploy a release):
- Go version v1.26.0+ (updated for security patches)
- [operator-sdk](https://github.com/operator-framework/operator-sdk) v1.42.3+ (as specified in Makefile)
- Docker version 17.03+

### Quick start

> **Important**: Kruize is deployed only into the operator's own namespace. Create the
> Kruize resource in that namespace and set `spec.namespace` to the same value. A
> resource anywhere else is ignored. See
> [Namespace requirement](docs/deployment.md#namespace-requirement).

1. Install the CRDs:
   ```sh
   make install
   ```

2. Deploy the operator for your platform:

   | Platform | Command | Namespace |
   |----------|---------|-----------|
   | OpenShift | `make deploy-openshift` | `openshift-tuning` |
   | Minikube | `make deploy-minikube` | `monitoring` |
   | KIND | `make deploy-kind` | `monitoring` |

   These use the released image from `quay.io/kruize/kruize-operator`. To run your own
   build, add `IMG=<registry>/kruize-operator:tag` and see
   [Building and development](docs/development.md).

3. Create a Kruize instance in the same namespace you deployed to in step 2:

   ```sh
   # OpenShift
   kubectl apply -f config/samples/v1alpha1_kruize.yaml -n openshift-tuning
   ```
   ```sh
   # Minikube/KIND
   kubectl apply -f config/samples/v1alpha1_kruize.yaml -n monitoring
   ```
   >**NOTE**: Before applying for Minikube/KIND, update [`config/samples/v1alpha1_kruize.yaml`](config/samples/v1alpha1_kruize.yaml):
   >- Set `cluster_type: "minikube"` or `cluster_type: "kind"`
   >- Set `namespace: "monitoring"` (instead of `"openshift-tuning"`)

4. Label the pods of the workloads you want optimized. The label goes on the pod
   template so that every pod the workload creates carries it:

   ```yaml
   apiVersion: apps/v1
   kind: Deployment
   spec:
     template:
       metadata:
         labels:
           ibm.runtimes.intelligence.monitoring: "true"
   ```

   For a workload that is already running. This rolls the pods:

   ```sh
   kubectl patch deployment <name> -n <namespace> -p \
     '{"spec":{"template":{"metadata":{"labels":{"ibm.runtimes.intelligence.monitoring":"true"}}}}}'
   ```

   Confirm the pods came back labelled:

   ```sh
   kubectl get pods -n <namespace> -l ibm.runtimes.intelligence.monitoring=true
   ```

   > **Important**: a workload is only optimized once its **pods** carry this label,
   > and nothing warns you if they do not. `kubectl label deployment` is not enough:
   > it labels the Deployment, not the pods.

For platform options, upgrading and uninstalling, see
[Deployment](docs/deployment.md).

## Contributing

We welcome your contributions! See [CONTRIBUTING.md](./CONTRIBUTING.md) for more details.

Join the [Kruize Slack](http://kruizeworkspace.slack.com/) to connect with the community, ask questions, and collaborate! 

or Scan the QR Code
![Slack QR code](docs/images/kruize_slack_QR.jpeg)

## License

Apache License 2.0, see [LICENSE](/LICENSE).
