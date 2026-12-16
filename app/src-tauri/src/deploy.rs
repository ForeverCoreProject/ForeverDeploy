//! Deploys: this repo's own make targets, with the rules of AGENTS.md around them. Nothing is applied that was not
//! first shown as a diff, and the live cluster only gets what is on origin/main.

use crate::run;
use crate::site::{Result, Target};
use serde::Serialize;
use sha2::{Digest, Sha256};
use std::path::Path;

/// One cluster object a diff changes.
#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub struct Object {
    pub kind: String,
    pub namespace: String,
    pub name: String,
}

impl Object {
    /// Changing it restarts a world server, which kicks everyone on that realm.
    pub fn is_world(&self) -> bool {
        matches!(self.kind.as_str(), "Deployment" | "StatefulSet") && (self.name == "worldserver" || self.name.starts_with("world-"))
    }
}

/// The objects in kubectl's diff: "diff -u -N <dir>/LIVE-1/apps.v1.Deployment.forever.web <dir>/MERGED-2/<same>".
pub fn objects(diff: &str) -> Vec<Object> {
    let mut found = Vec::new();
    for line in diff.lines().filter(|l| l.starts_with("diff ")) {
        let file = line.rsplit('/').next().unwrap_or_default();
        let parts: Vec<&str> = file.split('.').collect();
        // <group, with dots, or none>.<version>.<Kind>.<namespace or nothing>.<name, maybe with dots>
        let Some(kind) = parts.iter().position(|p| p.starts_with(|c: char| c.is_ascii_uppercase())) else { continue };
        if parts.len() > kind + 2 {
            found.push(Object { kind: parts[kind].into(), namespace: parts[kind + 1].into(), name: parts[kind + 2..].join(".") });
        }
    }
    found
}

/// True when the diff shows no change. Anything that is neither a section title nor empty is something to read.
pub fn is_empty(diff: &str) -> bool {
    diff.lines().all(|l| l.trim().is_empty() || l.starts_with("== "))
}

/// The same for two diffs that show the same changes: kubectl's temporary folders and the times are left out.
pub fn fingerprint(diff: &str) -> String {
    let mut hash = Sha256::new();
    for line in diff.lines() {
        let header = line.starts_with("diff ") || line.starts_with("--- /") || line.starts_with("+++ /");
        let kept = if header { line.split('\t').next().and_then(|l| l.rsplit('/').next()).unwrap_or_default() } else { line };
        hash.update(kept);
        hash.update("\n");
    }
    format!("{:x}", hash.finalize())
}

#[derive(Clone, Debug, Default, Serialize)]
pub struct Checkout {
    pub branch: String,
    pub commit: String,
    pub subject: String,
    /// Why the live cluster cannot be deployed to from here; empty when it can.
    pub blockers: Vec<String>,
}

/// The checkout against origin/main, which is fetched first.
pub async fn checkout(repo: &Path) -> Result<Checkout> {
    let git = |args: &'static [&'static str]| run::output("git", args, Some(repo));
    let fetched = git(&["fetch", "--quiet", "origin", "main"]).await;
    let mut c = Checkout {
        branch: git(&["rev-parse", "--abbrev-ref", "HEAD"]).await?.trim().into(),
        commit: git(&["rev-parse", "HEAD"]).await?.trim().into(),
        subject: git(&["log", "-1", "--format=%s"]).await?.trim().into(),
        blockers: Vec::new(),
    };
    if fetched.is_err() {
        c.blockers.push("origin/main could not be fetched, so this checkout may be out of date.".into());
    }
    if !git(&["status", "--porcelain"]).await?.trim().is_empty() {
        c.blockers.push("There are uncommitted changes. A deploy is a commit: commit and merge them first.".into());
    }
    if git(&["rev-parse", "origin/main"]).await?.trim() != c.commit {
        c.blockers.push(format!("This checkout ({}) is not at origin/main.", c.branch));
    }
    Ok(c)
}

pub async fn diff(repo: &Path, context: &str, target: &Target) -> Result<String> {
    let mut args = target.make("diff");
    args.push(format!("CONTEXT={context}"));
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    run::output("make", &args, Some(repo)).await
}

pub async fn apply(repo: &Path, context: &str, target: &Target, line: impl Fn(String)) -> Result<()> {
    let mut args = target.make("apply");
    args.extend([format!("CONTEXT={context}"), "CONFIRMED=1".into()]);
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    run::stream("make", &args, repo, line).await
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample(dir: &str, time: &str, tag: &str) -> String {
        format!("== realm forever (flavor forever)\n\
            diff -u -N /tmp/LIVE-{dir}/apps.v1.Deployment.forever.worldserver /tmp/MERGED-{dir}/apps.v1.Deployment.forever.worldserver\n\
            --- /tmp/LIVE-{dir}/apps.v1.Deployment.forever.worldserver\t{time}\n\
            +++ /tmp/MERGED-{dir}/apps.v1.Deployment.forever.worldserver\t{time}\n\
            @@ -1 +1 @@\n-  image: a:v1\n+  image: a:{tag}\n")
    }

    #[test]
    fn changed_objects() {
        let text = sample("1", "t", "v2")
            + "diff -u -N /t/LIVE-1/v1.ConfigMap.forever.overrides /t/MERGED-1/v1.ConfigMap.forever.overrides\n"
            + "diff -u -N /t/LIVE-1/rbac.authorization.k8s.io.v1.ClusterRole..web.reader /t/MERGED-1/rbac.authorization.k8s.io.v1.ClusterRole..web.reader\n";
        let found = objects(&text);
        assert_eq!(found.len(), 3);
        assert!(found[0].is_world());
        assert_eq!((found[1].kind.as_str(), found[1].name.as_str(), found[1].is_world()), ("ConfigMap", "overrides", false));
        assert_eq!((found[2].kind.as_str(), found[2].namespace.as_str(), found[2].name.as_str()), ("ClusterRole", "", "web.reader"));
    }

    #[test]
    fn the_same_change_has_the_same_fingerprint() {
        let first = fingerprint(&sample("111", "10:00", "v2"));
        assert_eq!(first, fingerprint(&sample("222", "10:05", "v2")));
        assert_ne!(first, fingerprint(&sample("111", "10:00", "v3")));
    }

    #[test]
    fn empty() {
        assert!(is_empty("== website\n\n"));
        assert!(!is_empty(&sample("1", "t", "v2")));
        assert!(!is_empty("== login\nnamespace x does not exist yet; an apply creates all of:\n  Deployment web"));
    }
}
