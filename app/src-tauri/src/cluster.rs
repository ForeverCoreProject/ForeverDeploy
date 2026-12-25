//! What runs in a cluster, read with kubectl (the caller's own cluster credentials).

use crate::run;
use crate::site::{Names, Realm, Result};
use serde::Serialize;
use serde_json::Value;

#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Workload {
    /// world, login, website or bots
    pub role: &'static str,
    pub title: String,
    /// The realm's REALM, empty for what is not a realm.
    pub realm: String,
    pub namespace: String,
    pub name: String,
    /// "Deployment" or "StatefulSet"
    pub kind: String,
    /// running, starting or stopped
    pub state: &'static str,
    pub version: String,
    pub restarts: i64,
    pub since: Option<String>,
    /// A world server the website manages: it knows this one's players.
    pub managed: bool,
    /// The version the checkout pins for it; empty when it pins none.
    pub pinned: String,
}

impl Workload {
    /// It runs something other than what the checkout pins, such as a test build: a deploy would replace it.
    pub fn drifted(&self) -> bool {
        !self.pinned.is_empty() && self.version != self.pinned
    }

    /// What to say before a deploy replaces it.
    pub fn replaced(&self) -> String {
        format!("{} runs {}, not {} as this checkout pins. Applying puts {} back, and a test build running there is gone.", self.title, self.version, self.pinned, self.pinned)
    }
}

/// Fills in what the checkout at `repo` pins for each workload.
pub fn pin(workloads: &mut [Workload], realms: &[Realm], repo: &std::path::Path) {
    let shared = crate::site::shared_pins(repo);
    for w in workloads {
        w.pinned = match w.role {
            "world" => realms.iter().find(|r| r.id == w.realm).map(|r| r.version.clone()).unwrap_or_default(),
            role => shared.get(role).cloned().unwrap_or_default(),
        };
    }
}

/// What a workload is, by where it runs: a realm group's namespace (one of the site's groups, or a known realm's) holds
/// world servers, the login's namespace (SITE_LOGIN_NAMESPACE) the login and the website, the bots' (SITE_BOTS_NAMESPACE) bot-chat.
/// "forever" is the namespace of before the realm groups, and "bots" the bots' namespace of before SITE_BOTS_NAMESPACE.
fn role(namespace: &str, name: &str, names: &Names, realms: &[Realm]) -> Option<&'static str> {
    let realm_group = names.groups.iter().any(|g| g == namespace) || realms.iter().any(|r| r.namespace == namespace && r.namespace != "forever");
    let login = namespace == "forever" || (!names.login.is_empty() && namespace == names.login);
    match (namespace, name) {
        ("forever", "worldserver") => Some("world"),
        (_, n) if realm_group && n.starts_with("world-") => Some("world"),
        (_, "bnetserver") if login => Some("login"),
        (_, "web") if login => Some("website"),
        (ns, "bot-chat") if ns == "forever" || ns == "bots" || (!names.bots.is_empty() && ns == names.bots) => Some("bots"),
        _ => None,
    }
}

/// The server's workloads out of `kubectl get deployments,statefulsets,pods,configmaps -A -o json`, realms first.
pub fn read(list: &Value, realms: &[Realm], names: &Names) -> Vec<Workload> {
    let items = list["items"].as_array().map(Vec::as_slice).unwrap_or_default();
    let text = |v: &Value| v.as_str().unwrap_or_default().to_string();
    let managed = managed_world(items, names);
    let mut found = Vec::new();
    for item in items.iter().filter(|i| i["kind"] == "Deployment" || i["kind"] == "StatefulSet") {
        let (namespace, name) = (text(&item["metadata"]["namespace"]), text(&item["metadata"]["name"]));
        let Some(role) = role(&namespace, &name, names, realms) else { continue };
        let wanted = item["spec"]["replicas"].as_i64().unwrap_or(1);
        let ready = item["status"]["readyReplicas"].as_i64().unwrap_or(0);
        let updated = item["kind"] != "Deployment" || item["status"]["updatedReplicas"].as_i64().unwrap_or(0) >= wanted;
        let containers = item["spec"]["template"]["spec"]["containers"].as_array().map(Vec::as_slice).unwrap_or_default();
        let image = containers.iter().find(|c| c["name"] == name.as_str()).or(containers.first()).map(|c| text(&c["image"])).unwrap_or_default();
        let (restarts, since) = pods(items, item);
        // a stub (ENABLED=0) runs nowhere, though its folder may name the same world server
        let realm = realms.iter().find(|r| r.enabled && r.namespace == namespace && r.workload == name);
        let title = match role {
            "world" => realm
                .map(|r| r.name.clone())
                .filter(|n| !n.is_empty())
                .or_else(|| cluster_name(items, &namespace, &name))
                .unwrap_or_else(|| format!("{namespace}/{}", name.trim_start_matches("world-"))),
            "login" => "Login server".into(),
            "website" => "Website".into(),
            _ => "Bot chat".into(),
        };
        found.push(Workload {
            role,
            title,
            realm: realm.map(|r| r.id.clone()).unwrap_or_default(),
            managed: role == "world" && managed.as_ref().is_some_and(|m| m.0 == namespace && m.1 == name),
            namespace,
            name,
            kind: text(&item["kind"]),
            state: if wanted == 0 { "stopped" } else if ready >= wanted && updated { "running" } else { "starting" },
            version: image.rsplit_once(':').map(|(_, tag)| tag.to_string()).unwrap_or(image),
            restarts,
            since,
            pinned: String::new(),
        });
    }
    let order = |r: &str| ["world", "login", "website", "bots"].iter().position(|x| *x == r);
    found.sort_by(|a, b| (order(a.role), &a.namespace, &a.name).cmp(&(order(b.role), &b.namespace, &b.name)));
    found
}

/// The realm's name as the cluster has it (its forever-env ConfigMap), for a realm the checkout does not know.
fn cluster_name(items: &[Value], namespace: &str, workload: &str) -> Option<String> {
    let config = match workload.strip_prefix("world-") {
        Some(ruleset) => format!("forever-env-{ruleset}"),
        None => "forever-env".into(),
    };
    let found = items.iter().find(|i| i["kind"] == "ConfigMap" && i["metadata"]["namespace"] == namespace && i["metadata"]["name"] == config.as_str())?;
    found["data"]["REALM_NAME"].as_str().filter(|n| !n.is_empty()).map(String::from)
}

/// (namespace, name) of the one world server the website manages: its REALM_NAMESPACE and WORLD_WORKLOAD, by default
/// the worldserver beside it.
fn managed_world(items: &[Value], names: &Names) -> Option<(String, String)> {
    let website = |i: &Value| role(i["metadata"]["namespace"].as_str().unwrap_or(""), i["metadata"]["name"].as_str().unwrap_or(""), names, &[]) == Some("website");
    let web = items.iter().find(|i| i["kind"] == "Deployment" && website(i))?;
    let env = web["spec"]["template"]["spec"]["containers"][0]["env"].as_array().map(Vec::as_slice).unwrap_or_default();
    let get = |k: &str| env.iter().find(|e| e["name"] == k).and_then(|e| e["value"].as_str()).map(String::from);
    let beside = web["metadata"]["namespace"].as_str()?.to_string();
    Some((get("REALM_NAMESPACE").unwrap_or(beside), get("WORLD_WORKLOAD").unwrap_or_else(|| "worldserver".into())))
}

/// Restarts of the workload's pods, and when the newest of them started.
fn pods(items: &[Value], workload: &Value) -> (i64, Option<String>) {
    let Some(labels) = workload["spec"]["selector"]["matchLabels"].as_object() else { return (0, None) };
    let mine = items.iter().filter(|p| {
        p["kind"] == "Pod"
            && p["metadata"]["namespace"] == workload["metadata"]["namespace"]
            && p["metadata"]["deletionTimestamp"].is_null()
            && labels.iter().all(|(k, v)| &p["metadata"]["labels"][k] == v)
    });
    let (mut restarts, mut since) = (0, None);
    for pod in mine {
        for c in pod["status"]["containerStatuses"].as_array().into_iter().flatten() {
            restarts += c["restartCount"].as_i64().unwrap_or(0);
        }
        since = since.max(pod["status"]["startTime"].as_str().map(String::from));
    }
    (restarts, since)
}

pub async fn workloads(context: &str, realms: &[Realm]) -> Result<Vec<Workload>> {
    let args = ["--context", context, "--request-timeout=20s", "get", "deployments,statefulsets,pods,configmaps", "-A", "-o", "json"];
    let text = run::output("kubectl", &args, None).await?;
    let list: Value = serde_json::from_str(&text).map_err(|e| format!("kubectl: {e}"))?;
    Ok(read(&list, realms, &Names::load()))
}

/// The kubectl arguments that start, stop or restart a workload.
pub fn action_args(context: &str, action: &str, w: &Workload) -> Option<Vec<String>> {
    let what = format!("{}/{}", w.kind.to_lowercase(), w.name);
    let mut args: Vec<String> = vec!["--context".into(), context.into(), "-n".into(), w.namespace.clone()];
    match action {
        "start" => args.extend(["scale".into(), what, "--replicas=1".into()]),
        "stop" => args.extend(["scale".into(), what, "--replicas=0".into()]),
        "restart" => args.extend(["rollout".into(), "restart".into(), what]),
        _ => return None,
    }
    Some(args)
}

#[cfg(test)]
pub mod tests {
    use super::*;
    use serde_json::json;

    fn deployment(ns: &str, name: &str, replicas: i64, ready: i64, env: Value) -> Value {
        json!({"kind": "Deployment", "metadata": {"namespace": ns, "name": name},
               "spec": {"replicas": replicas, "selector": {"matchLabels": {"app": name}},
                        "template": {"spec": {"containers": [{"name": name, "image": format!("r/{name}:v1"), "env": env}]}}},
               "status": {"readyReplicas": ready, "updatedReplicas": replicas}})
    }

    fn realm(id: &str, name: &str, namespace: &str, workload: &str) -> Realm {
        Realm { id: id.into(), name: name.into(), kind: "pve".into(), enabled: true, version: "v1".into(), namespace: namespace.into(), workload: workload.into() }
    }

    #[test]
    fn everything_in_one_namespace() {
        let pod = |start: &str, restarts: i64| json!({"kind": "Pod", "metadata": {"namespace": "forever", "labels": {"app": "worldserver"}},
            "status": {"startTime": start, "containerStatuses": [{"restartCount": restarts}]}});
        let list = json!({"items": [
            deployment("forever", "web", 1, 1, json!([])), deployment("forever", "worldserver", 1, 1, json!([])),
            deployment("forever", "bnetserver", 1, 0, json!([])), deployment("kube-system", "coredns", 1, 1, json!([])),
            pod("2026-12-15T10:00:00Z", 1), pod("2026-12-15T11:00:00Z", 2)]});
        let stub = Realm { enabled: false, ..realm("classic", "Classic", "forever", "worldserver") };
        let found = read(&list, &[stub, realm("forever", "Forever", "forever", "worldserver")], &Names::default());
        assert_eq!(found.iter().map(|w| w.role).collect::<Vec<_>>(), ["world", "login", "website"]);
        let world = &found[0];
        assert_eq!((world.title.as_str(), world.realm.as_str(), world.version.as_str(), world.state), ("Forever", "forever", "v1", "running"));
        assert!(world.managed);
        assert_eq!((world.restarts, world.since.as_deref()), (3, Some("2026-12-15T11:00:00Z")));
        assert_eq!(found[1].state, "starting");
    }

    /// The site's names, not this deployment's: its groups and its login's namespace. A group with no realm in the list
    /// any more is still read (a removed ruleset's server), and a namespace that is neither is not.
    #[test]
    fn a_namespace_per_realm_group() {
        let names = Names { login: "acme-login".into(), groups: vec!["acme-live".into(), "acme-beta".into()], bots: "acme-bots".into() };
        let env = json!([{"name": "REALM_NAMESPACE", "value": "acme-live"}, {"name": "WORLD_WORKLOAD", "value": "world-normal"}]);
        let list = json!({"items": [
            deployment("acme-live", "world-pvp", 0, 0, json!([])), deployment("acme-live", "world-normal", 1, 1, json!([])),
            deployment("acme-beta", "world-old", 1, 1, json!([])), deployment("forever-compose", "world-live-normal", 1, 1, json!([])),
            deployment("acme-login", "web", 1, 1, env), deployment("acme-login", "bnetserver", 1, 1, json!([])),
            deployment("wow-forever-login", "web", 1, 1, json!([])), deployment("acme-bots", "bot-chat", 1, 1, json!([]))]});
        let found = read(&list, &[realm("acme-live/normal", "Forever", "acme-live", "world-normal")], &names);
        assert_eq!(found.iter().map(|w| (w.title.as_str(), w.managed, w.state)).collect::<Vec<_>>(), [
            ("acme-beta/old", false, "running"), ("Forever", true, "running"), ("acme-live/pvp", false, "stopped"),
            ("Login server", false, "running"), ("Website", false, "running"), ("Bot chat", false, "running")]);
        // a group only the realm list knows; bot-chat outside the site's bots' namespace (and the old ones) is not read
        let other = read(&list, &[realm("acme-beta/old", "Old", "acme-beta", "world-old")], &Names::default());
        assert_eq!(other.iter().map(|w| w.title.as_str()).collect::<Vec<_>>(), ["Old"]);
    }

    #[test]
    fn the_names_a_site_chooses() {
        let env = |pairs: &[(&str, &str)]| pairs.iter().map(|(k, v)| (k.to_string(), v.to_string())).collect();
        let names = Names::of(env(&[("SITE_LOGIN_NAMESPACE", "l"), ("SITE_LIVE_GROUP", "a"), ("SITE_PTR_GROUP", ""), ("SITE_LTR_GROUP", "c"), ("SITE_BOTS_NAMESPACE", "b")]));
        assert_eq!(names, Names { login: "l".into(), groups: vec!["a".into(), "c".into()], bots: "b".into() });
    }

    #[test]
    fn actions() {
        let list = json!({"items": [deployment("forever", "worldserver", 1, 1, json!([]))]});
        let w = &read(&list, &[], &Names::default())[0];
        assert_eq!(action_args("forever", "restart", w).unwrap().join(" "), "--context forever -n forever rollout restart deployment/worldserver");
        assert_eq!(action_args("forever", "stop", w).unwrap().last().unwrap(), "--replicas=0");
        assert_eq!(action_args("forever", "delete", w), None);
    }
}
