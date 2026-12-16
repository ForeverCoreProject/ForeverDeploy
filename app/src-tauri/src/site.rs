//! The ForeverDeploy checkout and the site folder: what there is to deploy, and where.

use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

pub type Result<T> = std::result::Result<T, String>;

/// The cluster everyone plays on, and the one on this machine (the Makefile's CONTEXT).
pub const LIVE: &str = "forever";
pub const LOCAL: &str = "kind-forever";

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(default)]
pub struct Settings {
    /// The ForeverDeploy checkout deploys run from.
    pub repo: String,
    pub context: String,
    pub last_email: String,
}

impl Default for Settings {
    fn default() -> Self {
        let repo = std::env::var("FOREVER_DEPLOY_DIR").ok();
        let repo = repo.or_else(|| option_env!("FOREVER_DEPLOY_DIR").map(String::from)).unwrap_or_default();
        Self { repo, context: LIVE.into(), last_email: String::new() }
    }
}

pub fn config_dir() -> PathBuf {
    dirs::config_dir().unwrap_or_else(|| PathBuf::from(".")).join("forever-control")
}

impl Settings {
    pub fn load() -> Self {
        let read = std::fs::read(config_dir().join("settings.json")).ok();
        let mut s: Self = read.and_then(|b| serde_json::from_slice(&b).ok()).unwrap_or_default();
        if s.repo.is_empty() {
            s.repo = Self::default().repo;
        }
        if s.context != LOCAL {
            s.context = LIVE.into();
        }
        s
    }

    pub fn save(&self) -> Result<()> {
        write_private(&config_dir().join("settings.json"), &serde_json::to_vec_pretty(self).unwrap())
    }
}

/// Writes a file only its owner can read.
pub fn write_private(path: &Path, data: &[u8]) -> Result<()> {
    use std::io::Write;
    use std::os::unix::fs::OpenOptionsExt;
    let write = || -> std::io::Result<()> {
        std::fs::create_dir_all(path.parent().unwrap())?;
        let tmp = path.with_extension("tmp");
        let _ = std::fs::remove_file(&tmp);
        let mut f = std::fs::OpenOptions::new().write(true).create_new(true).mode(0o600).open(&tmp)?;
        f.write_all(data)?;
        std::fs::rename(tmp, path)
    };
    write().map_err(|e| format!("{}: {e}", path.display()))
}

/// KEY=value lines; comments go on their own line in these files (AGENTS.md).
pub fn parse_env(text: &str) -> BTreeMap<String, String> {
    let pair = |l: &str| l.split_once('=').map(|(k, v)| (k.trim().to_string(), v.trim().to_string()));
    text.lines().filter(|l| !l.trim_start().starts_with('#')).filter_map(pair).collect()
}

pub fn read_env(path: &Path) -> BTreeMap<String, String> {
    std::fs::read_to_string(path).map(|t| parse_env(&t)).unwrap_or_default()
}

/// The account-specific values, outside git (README, "Your site").
pub struct Site {
    pub dir: PathBuf,
    pub env: BTreeMap<String, String>,
}

impl Site {
    pub fn load() -> Result<Self> {
        let dir = match std::env::var_os("SITE_DIR") {
            Some(d) => PathBuf::from(d),
            None => dirs::home_dir().ok_or("no home folder")?.join(".config/forever/eks"),
        };
        let env = read_env(&dir.join("site.env"));
        if env.is_empty() {
            return Err(format!("No site.env in {}. The README's \"Your site\" section says how to make one.", dir.display()));
        }
        Ok(Self { dir, env })
    }

    pub fn get(&self, key: &str) -> Result<&str> {
        let value = self.env.get(key).map(String::as_str).filter(|v| !v.is_empty());
        value.ok_or_else(|| format!("site.env has no {key}"))
    }
}

/// A realm as the repo describes it: realms/<realm>/ or realms/<group>/<ruleset>/.
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Realm {
    /// The Makefile's REALM: "forever" or "wow-forever-live/pvp".
    pub id: String,
    pub name: String,
    pub kind: String,
    pub enabled: bool,
    /// The pinned world server build.
    pub version: String,
    pub namespace: String,
    pub workload: String,
}

pub fn realms(repo: &Path) -> Vec<Realm> {
    let mut found = Vec::new();
    for group in folders(&repo.join("realms")) {
        let dir = repo.join("realms").join(&group);
        if dir.join("realm.env").is_file() {
            found.push(realm(&dir, &group, "forever", "worldserver".into()));
        }
        for ruleset in folders(&dir) {
            if dir.join(&ruleset).join("realm.env").is_file() {
                found.push(realm(&dir.join(&ruleset), &format!("{group}/{ruleset}"), &group, format!("world-{ruleset}")));
            }
        }
    }
    found
}

fn realm(dir: &Path, id: &str, namespace: &str, workload: String) -> Realm {
    let env = read_env(&dir.join("realm.env"));
    let get = |k: &str| env.get(k).cloned().unwrap_or_default();
    Realm {
        id: id.into(),
        name: get("REALM_NAME"),
        kind: get("REALM_TYPE"),
        enabled: get("ENABLED") != "0",
        version: read_env(&dir.join("versions.env")).remove("WORLDSERVER_TAG").unwrap_or_default(),
        namespace: namespace.into(),
        workload,
    }
}

fn folders(dir: &Path) -> Vec<String> {
    let entries = std::fs::read_dir(dir).into_iter().flatten().flatten();
    let mut names: Vec<String> =
        entries.filter(|e| e.path().is_dir()).filter_map(|e| e.file_name().into_string().ok()).filter(|n| !n.starts_with('.')).collect();
    names.sort();
    names
}

/// What the checkout pins for what is not a realm: by workload role (login, website, bots).
pub fn shared_pins(repo: &Path) -> BTreeMap<&'static str, String> {
    let shared = read_env(&repo.join("versions.env"));
    let flavor = read_env(&repo.join("flavors/forever/versions.env"));
    let mut pins = BTreeMap::new();
    for (role, value) in [("login", flavor.get("BNETSERVER_TAG")), ("website", shared.get("WEB_TAG")), ("bots", shared.get("OLLAMA_TAG"))] {
        if let Some(v) = value.filter(|v| !v.is_empty()) {
            pins.insert(role, v.clone());
        }
    }
    pins
}

/// Something `make` can diff and apply on its own.
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Target {
    /// "login", "bots", "web" or "realm:<REALM>"
    pub id: String,
    pub title: String,
    pub detail: String,
}

impl Target {
    /// The make arguments of this target's diff or apply.
    pub fn make(&self, verb: &str) -> Vec<String> {
        match self.id.strip_prefix("realm:") {
            Some(realm) => vec![format!("realm-{verb}"), format!("REALM={realm}")],
            None => vec![format!("{}-{verb}", self.id)],
        }
    }
}

/// What this checkout's Makefile can deploy, in the order an apply of everything takes.
pub fn targets(repo: &Path) -> Vec<Target> {
    let makefile = std::fs::read_to_string(repo.join("Makefile")).unwrap_or_default();
    let has = |t: &str| makefile.lines().any(|l| l.starts_with(&format!("{t}-apply:")));
    let shared = |id: &str, title: &str, detail: &str| {
        has(id).then(|| Target { id: id.into(), title: title.into(), detail: detail.into() })
    };
    let mut list: Vec<Target> = Vec::new();
    list.extend(shared("login", "Login", "What every realm's login shares"));
    list.extend(shared("bots", "Bots", "The bots' chat model, shared by every realm"));
    let mut groups: Vec<String> = Vec::new();
    for r in realms(repo).into_iter().filter(|r| r.enabled) {
        if let Some((group, _)) = r.id.split_once('/') {
            if !groups.iter().any(|g| g == group) {
                groups.push(group.into());
                list.push(Target { id: format!("realm:{group}"), title: group.into(), detail: "What this group's realms share".into() });
            }
        }
        list.push(Target { id: format!("realm:{}", r.id), title: r.name.clone(), detail: format!("{} · {}", r.id, r.version) });
    }
    list.extend(shared("web", "Website", "Website, launcher and addon versions, news"));
    list
}

#[cfg(test)]
mod tests {
    use super::*;

    fn write(root: &Path, path: &str, text: &str) {
        let path = root.join(path);
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(path, text).unwrap();
    }

    #[test]
    fn one_folder_per_realm() {
        let dir = tempfile::tempdir().unwrap();
        let repo = dir.path();
        write(repo, "Makefile", "login-apply: x\nweb-apply: x\nrealm-apply: x\n");
        write(repo, "realms/forever/realm.env", "# ENABLED=0\nREALM_NAME=Forever\nREALM_TYPE=pve\n");
        write(repo, "realms/forever/versions.env", "WORLDSERVER_TAG=v1\n");
        write(repo, "realms/classic/realm.env", "ENABLED=0\nREALM_NAME=Classic\n");
        let found = realms(repo);
        assert_eq!(found.len(), 2);
        assert!(!found[0].enabled && found[1].enabled);
        assert_eq!((found[1].namespace.as_str(), found[1].workload.as_str(), found[1].version.as_str()), ("forever", "worldserver", "v1"));
        let ids: Vec<String> = targets(repo).into_iter().map(|t| t.id).collect();
        assert_eq!(ids, ["login", "realm:forever", "web"], "no bots target in this Makefile, no stub");
    }

    #[test]
    fn realm_groups() {
        let dir = tempfile::tempdir().unwrap();
        let repo = dir.path();
        write(repo, "Makefile", "bots-apply: x\nlogin-apply: x\nweb-apply: x\nrealm-apply: x\n");
        write(repo, "realms/live/normal/realm.env", "REALM_NAME=Forever\n");
        write(repo, "realms/live/pvp/realm.env", "REALM_NAME=Forever PvP\n");
        write(repo, "realms/ptr/normal/realm.env", "REALM_NAME=PTR\nENABLED=0\n");
        let pvp = &realms(repo)[1];
        assert_eq!((pvp.id.as_str(), pvp.namespace.as_str(), pvp.workload.as_str()), ("live/pvp", "live", "world-pvp"));
        let list = targets(repo);
        let ids: Vec<&str> = list.iter().map(|t| t.id.as_str()).collect();
        assert_eq!(ids, ["login", "bots", "realm:live", "realm:live/normal", "realm:live/pvp", "web"]);
        assert_eq!(list[4].make("apply"), ["realm-apply", "REALM=live/pvp"]);
        assert_eq!(list[0].make("diff"), ["login-diff"]);
    }
}
