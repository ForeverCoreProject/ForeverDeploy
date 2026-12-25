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

/// The site folder, as the Makefile finds it: SITE_DIR, else the SITE_DIR that ~/.config/forever/forever.mk sets, else
/// ~/.config/forever/eks.
pub fn site_dir() -> Result<PathBuf> {
    if let Some(d) = std::env::var_os("SITE_DIR") {
        return Ok(PathBuf::from(d));
    }
    let home = dirs::home_dir().ok_or("no home folder")?;
    let mk = std::fs::read_to_string(home.join(".config/forever/forever.mk")).unwrap_or_default();
    Ok(site_dir_in(&mk, &home).unwrap_or_else(|| home.join(".config/forever/eks")))
}

/// The SITE_DIR a forever.mk sets (SITE_DIR := …, ?= or =), with $(HOME), ${HOME} or a leading ~ as the home folder.
fn site_dir_in(mk: &str, home: &Path) -> Option<PathBuf> {
    fn set(rest: &str) -> Option<&str> {
        rest.trim_start().trim_start_matches([':', '?']).strip_prefix('=').map(str::trim)
    }
    let value = mk.lines().filter_map(|l| l.trim().strip_prefix("SITE_DIR")).filter_map(set).last()?;
    let home = home.display().to_string();
    let value = value.replace("$(HOME)", &home).replace("${HOME}", &home);
    let value = match value.strip_prefix('~') {
        Some(rest) if rest.is_empty() || rest.starts_with('/') => format!("{home}{rest}"),
        _ => value,
    };
    (!value.is_empty()).then(|| PathBuf::from(value))
}

/// The realm list: the site's realms/, else the checkout's example (README, "Your realms"), as the Makefile reads it.
pub fn realm_list(repo: &Path) -> PathBuf {
    site_dir().map(|d| d.join("realms")).ok().filter(|d| d.is_dir()).unwrap_or_else(|| repo.join("realms"))
}

impl Site {
    pub fn load() -> Result<Self> {
        let dir = site_dir()?;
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

/// The names a site chooses (README, "Your site"): the login's namespace and the realm groups'. The site's site.env
/// wins; what it leaves out is the checkout's site.defaults.env.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Names {
    pub login: String,
    pub groups: Vec<String>,
    /// The bots' namespace (SITE_BOTS_NAMESPACE): bot-chat.
    pub bots: String,
}

impl Names {
    pub fn load() -> Self {
        let defaults = read_env(&Path::new(&Settings::load().repo).join("site.defaults.env"));
        let site = site_dir().map(|d| read_env(&d.join("site.env"))).unwrap_or_default();
        Self::of(defaults.into_iter().chain(site).collect())
    }

    pub(crate) fn of(env: BTreeMap<String, String>) -> Self {
        let get = |k: &str| env.get(k).cloned().filter(|v| !v.is_empty());
        let groups = ["SITE_LIVE_GROUP", "SITE_PTR_GROUP", "SITE_LTR_GROUP"].into_iter().filter_map(get).collect();
        Self { login: get("SITE_LOGIN_NAMESPACE").unwrap_or_default(), groups, bots: get("SITE_BOTS_NAMESPACE").unwrap_or_default() }
    }
}

/// A realm as the realm list describes it: <realm>/ or <group>/<ruleset>/.
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Realm {
    /// The Makefile's REALM: "forever" or "<group>/<ruleset>", such as "live/pvp".
    pub id: String,
    pub name: String,
    pub kind: String,
    pub enabled: bool,
    /// The pinned world server build.
    pub version: String,
    pub namespace: String,
    pub workload: String,
}

/// The realms of the checkout's site (realm_list).
pub fn realms(repo: &Path) -> Vec<Realm> {
    realms_in(&realm_list(repo))
}

pub fn realms_in(list: &Path) -> Vec<Realm> {
    let mut found = Vec::new();
    for group in folders(list) {
        let dir = list.join(&group);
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
    targets_in(repo, &realm_list(repo))
}

/// The same, with the realm list at `list`.
pub fn targets_in(repo: &Path, realm_list: &Path) -> Vec<Target> {
    let makefile = std::fs::read_to_string(repo.join("Makefile")).unwrap_or_default();
    let has = |t: &str| makefile.lines().any(|l| l.starts_with(&format!("{t}-apply:")));
    let shared = |id: &str, title: &str, detail: &str| {
        has(id).then(|| Target { id: id.into(), title: title.into(), detail: detail.into() })
    };
    let mut list: Vec<Target> = Vec::new();
    list.extend(shared("login", "Login", "What every realm's login shares"));
    list.extend(shared("bots", "Bots", "The bots' chat model, shared by every realm"));
    let mut groups: Vec<String> = Vec::new();
    for r in realms_in(realm_list).into_iter().filter(|r| r.enabled) {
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
        let found = realms_in(&repo.join("realms"));
        assert_eq!(found.len(), 2);
        assert!(!found[0].enabled && found[1].enabled);
        assert_eq!((found[1].namespace.as_str(), found[1].workload.as_str(), found[1].version.as_str()), ("forever", "worldserver", "v1"));
        let ids: Vec<String> = targets_in(repo, &repo.join("realms")).into_iter().map(|t| t.id).collect();
        assert_eq!(ids, ["login", "realm:forever", "web"], "no bots target in this Makefile, no stub");
    }

    #[test]
    fn realm_groups() {
        let dir = tempfile::tempdir().unwrap();
        let repo = dir.path();
        write(repo, "Makefile", "bots-apply: x\nlogin-apply: x\nweb-apply: x\nrealm-apply: x\n");
        // the realm list is the site's, outside the checkout
        let site = tempfile::tempdir().unwrap();
        write(site.path(), "realms/live/normal/realm.env", "REALM_NAME=Forever\n");
        write(site.path(), "realms/live/pvp/realm.env", "REALM_NAME=Forever PvP\n");
        write(site.path(), "realms/ptr/normal/realm.env", "REALM_NAME=PTR\nENABLED=0\n");
        let list_dir = site.path().join("realms");
        let pvp = &realms_in(&list_dir)[1];
        assert_eq!((pvp.id.as_str(), pvp.namespace.as_str(), pvp.workload.as_str()), ("live/pvp", "live", "world-pvp"));
        let list = targets_in(repo, &list_dir);
        let ids: Vec<&str> = list.iter().map(|t| t.id.as_str()).collect();
        assert_eq!(ids, ["login", "bots", "realm:live", "realm:live/normal", "realm:live/pvp", "web"]);
        assert_eq!(list[4].make("apply"), ["realm-apply", "REALM=live/pvp"]);
        assert_eq!(list[0].make("diff"), ["login-diff"]);
    }

    /// The site is where the Makefile finds it: forever.mk's SITE_DIR, the last one set.
    #[test]
    fn the_site_forever_mk_names() {
        let home = Path::new("/home/x");
        let mk = "# SITE_DIR := /no\nSITE_DIR := $(HOME)/Sites/Mine\nSECRETS := ~/s.env\n";
        assert_eq!(site_dir_in(mk, home), Some(PathBuf::from("/home/x/Sites/Mine")));
        assert_eq!(site_dir_in("SITE_DIR ?= ~/a\nSITE_DIR = ${HOME}/b\n", home), Some(PathBuf::from("/home/x/b")));
        assert_eq!(site_dir_in("SITE_DIR=~/a\n", home), Some(PathBuf::from("/home/x/a")));
        assert_eq!(site_dir_in("SITE_DIRS := /no\nSECRETS := /s\n", home), None);
        assert_eq!(site_dir_in("SITE_DIR := /yes\nSITE_DIRS := /no\n", home), Some(PathBuf::from("/yes")));
        assert_eq!(site_dir_in("", home), None);
    }
}
