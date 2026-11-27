# Implementation roadmap

This repository is planning-only. The following stages start after review.

| Stage | Deliverable | Exit gate |
| --- | --- | --- |
| 1. Foundation | Go module, protobuf/Buf generation, PostgreSQL migrations, Docker Compose, config/logging, CI | Reproducible Linux build and protocol generation |
| 2. Room engine | Actor-owned rooms, bounded sessions, permissions, queue, gRPC stream and recovery | Concurrency, backpressure, permission, and race tests pass |
| 3. Sync engine | Clock estimator, scheduled prepare/ready/start, drift policy, simulator | Deterministic three-client headless demo, including reconnect |
| 4. Performance | Load generator, network fault profiles, benchmarks and telemetry | Published measurements with hardware and workload |
| 5. Apple demo client | SwiftUI iOS/macOS shell, AVAudioEngine demo provider, room and diagnostics UI | Xcode build, XCTest, device audio measurements |
| 6. Android demo client | Compose shell, native demo provider, room and diagnostics UI | Android build, JUnit, device audio measurements |
| 7. MusicKit gate | Official API/terms verification, authorization, catalog and provider probes | Written capability and policy decision before enabling sync |
| 8. Production readiness | Security, accessibility, resilience, deployment and final report | Cross-platform validation and reproducible release gate |

## Expected development environments

Linux supports Go, PostgreSQL, protocol generation, simulator, benchmarks, and Android when the SDK is installed. SwiftUI and native Apple Music require macOS and Xcode; Linux cannot validate those builds. Pin tool versions when implementation begins. Format and run relevant tests and static analysis after each stage. Record architecture changes in ADRs.
