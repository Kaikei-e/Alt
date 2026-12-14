# rask-log-aggregator/CLAUDE.md

## Overview

High-performance log aggregation service. **Rust 1.100.1+ (2024 Edition)**, **Axum**, **ClickHouse**.

> Details: `docs/services/rask-log-aggregator.md`

## Commands

```bash
# Test (TDD first)
cargo test

# Benchmarks
cargo bench

# Run
cargo run --release
```

## TDD Workflow

**IMPORTANT**: Write failing tests BEFORE implementation.

- **Unit**: Hand-written mock structs implementing `LogExporter`/`OTelExporter` (no `mockall` dependency in this crate)
- **Integration**: Use `axum-test` for in-memory handler testing
- **Performance**: Use `criterion` for benchmarking

## Critical Rules

1. **Rust 2024 Edition**: Use `async fn` in traits directly (no `async_trait`)
2. **No `static mut`**: Use `OnceCell` or `Mutex` instead
3. **Edition Hygiene**: `lib.rs` enforces `#![deny(warnings)]`, `#![deny(rust_2018_idioms)]`, `#![deny(rust_2024_compatibility)]`, `#![warn(clippy::pedantic)]`
4. **Zero-Copy**: Prefer `bytes::Bytes` over owned allocations
