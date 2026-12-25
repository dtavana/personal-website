---
slug: webhooks-as-a-service
title: "Webhooks-as-a-Service"
summary: "Serverless webhook dispatch middleman built at WPI with TypeScript, AWS Lambda, and DynamoDB."
status: "Completed"
featured: true
repo: ""
demo: ""
date: "2022-12-01"
tags:
  - "TypeScript"
  - "AWS Lambda"
  - "DynamoDB"
  - "Serverless"
---

## Overview

Built at Worcester Polytechnic Institute (September 2022 – December 2022), Webhooks-as-a-Service is a scalable webhook dispatch system acting as a reliable intermediary between two webhook endpoints.

## Architecture

- **Serverless Compute**: Implemented webhook routing and dispatch logic in TypeScript running on AWS Lambda.
- **Event Persistence**: Used Amazon DynamoDB to store and process high-throughput webhook events.
