//! `wf` — the wonderful harness entry point.
//!
//! This is a bootstrap stub. The real CLI, plugin registry, and turn engine are
//! specified under `docs/` and tracked as issues under `issues/`. Keeping a
//! compilable binary here ensures CI has a build target from commit one.

fn main() -> anyhow::Result<()> {
    println!(
        "wonderful {} — bootstrap stub. See docs/ and issues/.",
        env!("CARGO_PKG_VERSION")
    );
    Ok(())
}
