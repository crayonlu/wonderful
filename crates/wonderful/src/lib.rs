//! Library root for the wonderful harness. Intentionally empty until the plugin
//! registry (issue `0001`) lands.

/// Semantic version of the harness, exposed for `wf --version` and diagnostics.
pub const VERSION: &str = env!("CARGO_PKG_VERSION");
