---
slug: k3s-homelab
title: "Bare Metal Kubernetes Homelab"
summary: "Three-node k3s cluster on Intel N100 mini PCs managed with Ansible, FluxCD, Pangolin tunneling, Longhorn, and CloudNativePG."
status: "Active"
featured: true
repo: "https://github.com/dtavana/homelab"
demo: "https://dtavana.dev"
date: "2025-06-01"
tags:
  - "Kubernetes"
  - "k3s"
  - "FluxCD"
  - "Ansible"
  - "SOPS"
---

## Overview

A bare-metal k3s cluster running across three Intel N100 mini PC nodes. Provisioned reproducibly with Ansible and reconciled continuously via FluxCD GitOps to host self-hosted services, home automation workflows, and personal backend APIs.

## Architecture Highlights

- **Infrastructure as Code**: Ansible handles node configuration, networking, and k3s bootstrapping so the cluster is rebuildable without relying on memory.
- **GitOps & Secrets**: FluxCD synchronizes `infrastructure/` and `apps/` Kustomizations from Git, with sensitive credentials encrypted via SOPS + PGP.
- **Secure Ingress**: Public services are exposed safely through Pangolin tunneling and NGINX Ingress, while internal-only services and APIs stay isolated on `nginx-internal` and Kubernetes `NetworkPolicy` rules.
- **Self-Hosted Workloads**: Runs Home Assistant, Pi-hole, Longhorn storage, CloudNativePG Postgres, monitoring, and this personal website.
