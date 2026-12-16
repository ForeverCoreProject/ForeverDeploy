//! The website's admin API (ForeverLauncher docs/ADMIN_API.md), with the login's token. The website checks the token and
//! the account's level itself on every call.

use crate::site::Result;
use reqwest::Method;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::time::Duration;

pub struct Website {
    http: reqwest::Client,
    base: String,
    token: String,
}

#[derive(Debug, PartialEq)]
pub enum Failure {
    /// The login no longer counts: expired, or the account is not an administrator (any more).
    LoggedOut(&'static str),
    PlayersOnline(Vec<String>),
    NotFound,
    /// No answer: the tunnel may be gone.
    Unreachable,
    Other(String),
}

impl std::fmt::Display for Failure {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Failure::LoggedOut(why) => f.write_str(why),
            Failure::PlayersOnline(p) => write!(f, "Players are online: {}", p.join(", ")),
            Failure::NotFound => f.write_str("The website does not have this yet: it needs a newer version."),
            Failure::Unreachable => f.write_str("The website does not answer."),
            Failure::Other(e) => f.write_str(e),
        }
    }
}

type Answer<T> = std::result::Result<T, Failure>;

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Status {
    pub players: Vec<String>,
    pub bots_online: u32,
    pub realm: RealmStatus,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct RealmStatus {
    pub name: String,
    pub online: bool,
}

pub fn parse(status: u16, text: &str) -> Answer<Value> {
    let body: Value = serde_json::from_str(text).unwrap_or_default();
    let code = body["error"].as_str().unwrap_or_default();
    let other = |m: &str| Err(Failure::Other(m.into()));
    match (status, code) {
        (200..=299, _) if body.is_object() => Ok(body),
        (401, _) => Err(Failure::LoggedOut("The login has expired: log in again.")),
        (403, _) => Err(Failure::LoggedOut("This account is not a server administrator.")),
        (429, _) => other("Too many failed logins from this address: try again in an hour."),
        (409, "players_online") => Err(Failure::PlayersOnline(serde_json::from_value(body["players"].clone()).unwrap_or_default())),
        (409, "own_account") => other("You cannot change the level of your own account."),
        (404, "account_not_found") => other("That game account no longer exists."),
        (404 | 405, _) => Err(Failure::NotFound),
        (503, "database_unavailable") => other("The website cannot reach the login database."),
        (502, "orchestrator_error") => other("The website could not reach the cluster."),
        (400..=499, e) if !e.is_empty() => other(e),
        _ => Err(Failure::Other(format!("The website answered with an error ({status})."))),
    }
}

/// The console answers 200 for a refused command too.
fn said(answer: &Value) -> Answer<String> {
    let output = answer["output"].as_str().unwrap_or_default().trim().to_string();
    match answer["ok"].as_bool() {
        Some(true) => Ok(output),
        _ if output.is_empty() => Err(Failure::Other("The server refused it and gave no reason.".into())),
        _ => Err(Failure::Other(output)),
    }
}

impl Website {
    /// `port` is the local end of the tunnel (tunnel.rs).
    pub fn new(port: u16, token: &str) -> Result<Self> {
        let http = reqwest::Client::builder()
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .connect_timeout(Duration::from_secs(5))
            .timeout(Duration::from_secs(30))
            .build()
            .map_err(|e| e.to_string())?;
        Ok(Self { http, base: format!("http://127.0.0.1:{port}/api/admin"), token: token.into() })
    }

    async fn call(&self, method: Method, path: &str, query: &[(&str, &str)], body: Option<Value>) -> Answer<Value> {
        let mut req = self.http.request(method, format!("{}{path}", self.base)).query(query).bearer_auth(&self.token);
        if let Some(b) = body {
            req = req.json(&b);
        }
        let unreachable = |_| Failure::Unreachable;
        let res = req.send().await.map_err(unreachable)?;
        let status = res.status().as_u16();
        parse(status, &res.text().await.map_err(unreachable)?)
    }

    pub async fn require_admin(&self) -> Answer<()> {
        match self.call(Method::GET, "/me", &[], None).await?["admin"] {
            Value::Bool(true) => Ok(()),
            _ => Err(Failure::LoggedOut("This account is not a server administrator.")),
        }
    }

    pub async fn status(&self) -> Answer<Status> {
        let answer = self.call(Method::GET, "/status", &[], None).await?;
        serde_json::from_value(answer).map_err(|_| Failure::Other("The website gave an unexpected answer.".into()))
    }

    pub async fn server(&self, action: &str, component: &str, force: bool) -> Answer<()> {
        let body = json!({"action": action, "component": component, "force": force});
        self.call(Method::POST, "/server", &[], Some(body)).await.map(|_| ())
    }

    /// Runs a worldserver command; what the server said, as an error when it refused.
    pub async fn console(&self, command: &str) -> Answer<String> {
        said(&self.call(Method::POST, "/console", &[], Some(json!({"command": command}))).await?)
    }

    pub async fn accounts(&self, query: &str) -> Answer<Value> {
        self.call(Method::GET, "/accounts", &[("q", query)], None).await
    }

    pub async fn set_level(&self, account: u32, security: u8, realm: i64) -> Answer<()> {
        let body = json!({"security": security, "realm": realm});
        self.call(Method::PUT, &format!("/accounts/{account}/level"), &[], Some(body)).await.map(|_| ())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_a_json_object_is_a_yes() {
        assert!(parse(200, r#"{"admin":true}"#).is_ok());
        assert!(parse(200, "<html>a captive portal</html>").is_err());
        assert!(parse(200, "").is_err());
    }

    #[test]
    fn a_refused_command_is_an_error() {
        assert_eq!(said(&json!({"ok": true, "output": " done\n"})), Ok("done".into()));
        assert_eq!(said(&json!({"ok": false, "output": "Player not found!"})), Err(Failure::Other("Player not found!".into())));
        assert!(said(&json!({"output": "x"})).is_err());
    }

    #[test]
    fn refusals() {
        assert!(matches!(parse(401, "{}"), Err(Failure::LoggedOut(_))));
        assert!(matches!(parse(403, r#"{"error":"forbidden"}"#), Err(Failure::LoggedOut(_))));
        assert_eq!(parse(409, r#"{"error":"players_online","players":["Arthas"]}"#), Err(Failure::PlayersOnline(vec!["Arthas".into()])));
        assert_eq!(parse(405, r#"{"detail":"Method Not Allowed"}"#), Err(Failure::NotFound), "a website from before account search");
        assert!(matches!(parse(404, r#"{"error":"account_not_found"}"#), Err(Failure::Other(_))));
        assert_eq!(parse(400, r#"{"error":"too low"}"#), Err(Failure::Other("too low".into())));
    }
}
