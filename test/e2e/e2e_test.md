# E2E Tests

## Overview

The e2e tests validate the complete Kruize operator deployment workflow on existing Kubernetes clusters. Tests are designed to work with **kind**, **minikube** and **openshift** clusters without requiring cluster creation/deletion. The tests automatically install cluster-appropriate Prometheus versions.

## Prerequisites

### Required
1. **Kubernetes Cluster**: kind, minikube or openshift cluster running and accessible
2. **kubectl**: Configured to access the cluster

## Command-Line Flags

### Core Flags

| Flag | Default | Description                                                                                                                                          |
|------|---------|------------------------------------------------------------------------------------------------------------------------------------------------------|
| `--cluster-type` | `kind` | Cluster type: `kind`, `minikube` or openshift                                                                                                        |
| `--namespace` | Auto-detected | Target namespace for Kruize deployment<br>• kind/minikube: `monitoring`<br>• openshift: `openshift-tuning` <br>• Can be overridden to any custom namespace |
| `--operator-image` | From Makefile | Operator image (reads IMAGE_TAG_BASE:VERSION from Makefile)                                                                                          |
| `--kruize-image` | Operator default | Operand Autotune image; set on the operator as `DEFAULT_AUTOTUNE_IMAGE` |
| `--kruize-ui-image` | Operator default | Operand UI image; set on the operator as `DEFAULT_AUTOTUNE_UI_IMAGE` |

## Usage Examples

### Basic Usage

```bash
# Run on kind cluster (default)
go test ./test/e2e/... -v

# Run on openshift cluster
go test ./test/e2e/... -v -- -cluster-type=openshift
```

### Custom Configuration

```bash
# Custom namespace
go test ./test/e2e/... -v -- -cluster-type=kind -namespace=my-namespace

# Custom operator image
go test ./test/e2e/... -v -- -operator-image=quay.io/kruize/kruize-operator:0.0.2

# Custom Kruize images
go test ./test/e2e/... -v -- \
  -kruize-image=quay.io/kruize/autotune_operator:0.8 \
  -kruize-ui-image=quay.io/kruize/kruize-ui:latest

# Complete custom setup
go test ./test/e2e/... -v -- \
  -cluster-type=minikube \
  -namespace=my-namespace \
  -operator-image=quay.io/kruize/kruize-operator:latest \
  -kruize-image=quay.io/kruize/autotune_operator:latest \
  -kruize-ui-image=quay.io/kruize/kruize-ui:latest
```

### With Ginkgo Flags

```bash
# Verbose Ginkgo output
go test ./test/e2e/... -v -ginkgo.v -- -cluster-type=kind

# Run specific test
go test ./test/e2e/... -v -ginkgo.focus="should deploy Kruize" -- -cluster-type=kind

# View available flags
go test -c ./test/e2e/...
./e2e.test -help
```

## Using Make Commands

The project provides a convenient `make test-e2e` target that simplifies running e2e tests with various configurations.

### Available Make Parameters

| Parameter | Description | Example |
|-----------|-------------|---------|
| `CLUSTER_TYPE` | Cluster type: `kind`, `minikube`, or `openshift` (default: `openshift`) | `CLUSTER_TYPE=kind` |
| `NAMESPACE` | Target namespace for deployment | `NAMESPACE=monitoring` |
| `OPERATOR_IMAGE` | Custom operator image | `OPERATOR_IMAGE=quay.io/kruize/kruize-operator:0.0.2` |
| `KRUIZE_IMAGE` | Custom Kruize/Autotune image | `KRUIZE_IMAGE=quay.io/kruize/autotune_operator:latest` |
| `KRUIZE_UI_IMAGE` | Custom Kruize UI image | `KRUIZE_UI_IMAGE=quay.io/kruize/kruize-ui:latest` |

### Make Usage Examples

```bash
# Run on openshift cluster (default)
make test-e2e

# Run on kind cluster
make test-e2e CLUSTER_TYPE=kind

# Run on minikube cluster
make test-e2e CLUSTER_TYPE=minikube

# Custom namespace on kind
make test-e2e CLUSTER_TYPE=kind NAMESPACE=monitoring

# Custom Kruize images on kind
make test-e2e CLUSTER_TYPE=kind \
  KRUIZE_IMAGE=quay.io/kruize/autotune_operator:latest \
  KRUIZE_UI_IMAGE=quay.io/kruize/kruize-ui:latest

# Complete custom setup
make test-e2e CLUSTER_TYPE=kind \
  NAMESPACE=monitoring \
  OPERATOR_IMAGE=quay.io/kruize/kruize-operator:0.0.2 \
  KRUIZE_IMAGE=quay.io/kruize/autotune:latest \
  KRUIZE_UI_IMAGE=quay.io/kruize/kruize-ui:latest
```
