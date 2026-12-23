# kruize-operator

A Kubernetes Operator to automate deployment of [Kruize Autotune](https://github.com/kruize/autotune), a resource optimization tool for Kubernetes workloads.

## Description

The Kruize operator simplifies deployment and management of Kruize on Kubernetes and OpenShift clusters. It provides a declarative way to configure and deploy Kruize components including the core Kruize service and UI through Custom Resource Definitions (CRDs).

For examples of running Kruize and the operator, see [kruize-demos](https://github.com/kruize/kruize-demos/tree/main/monitoring/local_monitoring). You can customize the YAML file (found in config/samples) to deploy with your preferred options.

## Documentation

| Guide | Contents |
|-------|----------|
| [Deployment](docs/deployment.md) | Platform overlays, namespace requirement, storage, upgrade note, uninstalling |
| [Configuration](docs/configuration.md) | Environment variables, custom operand images, finalizer timeout |
| [Security](docs/security.md) | OLM role aggregation (CVE-2026-133354) and how to disable it |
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
- A default StorageClass — the operator creates only the database
  PersistentVolumeClaim and the cluster provisions the volume. See
  [Storage](docs/deployment.md#storage).

**For Building/Development:**
- Go version v1.26.0+ (updated for security patches)
- [operator-sdk](https://github.com/operator-framework/operator-sdk) v1.42.3+ (as specified in Makefile)
- Docker version 17.03+

### Quick start

> **Important**: Kruize is deployed only into the operator's own namespace. A Kruize
> resource must be created in that namespace, and its `spec.namespace` must match.
> A resource created anywhere else is ignored, and one whose `spec.namespace` differs
> from its own namespace is rejected with a terminal error. See
> [Namespace requirement](docs/deployment.md#namespace-requirement).

1. Build and push your image:
   ```sh
   make docker-build docker-push IMG=<some-registry>/kruize-operator:tag
   ```
   **NOTE:** Ensure the image is published to a registry accessible from your cluster.

2. Install the CRDs:
   ```sh
   make install
   ```

3. Deploy the operator. Run **one** of these, for your platform only — each
   overlay installs its own controller and the cluster-scoped objects share fixed
   names, so running a second one takes the operand bindings away from the first:

   | Platform | Command | Namespace |
   |----------|---------|-----------|
   | OpenShift | `make deploy-openshift IMG=<registry>/kruize-operator:tag` | `openshift-tuning` |
   | Minikube | `make deploy-minikube IMG=<registry>/kruize-operator:tag` | `monitoring` |
   | KIND | `make deploy-kind IMG=<registry>/kruize-operator:tag` | `monitoring` |

4. Create a Kruize instance. Again **one** only, matching the overlay you deployed in
   step 3 — the namespace must be the operator's own:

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

5. Label the pods of the workloads you want optimized. The label belongs on the pod
   template, so every pod the workload creates carries it:

   ```yaml
   apiVersion: apps/v1
   kind: Deployment
   spec:
     template:
       metadata:
         labels:
           ibm.runtimes.intelligence.monitoring: "true"
   ```

   For a workload that is already running — this rolls the pods:

   ```sh
   kubectl patch deployment <name> -n <namespace> -p \
     '{"spec":{"template":{"metadata":{"labels":{"ibm.runtimes.intelligence.monitoring":"true"}}}}}'
   ```

   Confirm the pods came back labelled:

   ```sh
   kubectl get pods -n <namespace> -l ibm.runtimes.intelligence.monitoring=true
   ```

   > **Important**: a workload is only picked up for optimization once its **pods**
   > carry this label, and nothing fails or warns if they do not. `kubectl label
   > deployment` does not achieve this — it labels the Deployment object only, leaving
   > the pods unlabelled.

For platform options, the upgrade step and uninstalling, see
[Deployment](docs/deployment.md).

## Contributing

We welcome your contributions! See [CONTRIBUTING.md](./CONTRIBUTING.md) for more details.

Join the [Kruize Slack](http://kruizeworkspace.slack.com/) to connect with the community, ask questions, and collaborate! 

or Scan the QR Code
![Slack QR code](docs/images/kruize_slack_QR.jpeg)

## License

Apache License 2.0, see [LICENSE](/LICENSE).
