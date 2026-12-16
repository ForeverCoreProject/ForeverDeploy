//! Runs make, git and kubectl, as a terminal in the checkout would.

use crate::site::{Result, Site};
use std::path::Path;
use std::process::Stdio;
use tokio::io::{AsyncBufReadExt, AsyncRead, BufReader};
use tokio::process::Command;

/// An app opened from the Finder has only the system's PATH: add where the tools are installed.
fn path() -> std::ffi::OsString {
    let mut dirs: Vec<std::path::PathBuf> = std::env::var_os("PATH").map(|p| std::env::split_paths(&p).collect()).unwrap_or_default();
    let home = dirs::home_dir().unwrap_or_default();
    for dir in ["/opt/homebrew/bin".into(), "/usr/local/bin".into(), home.join(".rd/bin"), home.join(".asdf/shims")] {
        if !dirs.contains(&dir) {
            dirs.push(dir);
        }
    }
    std::env::join_paths(dirs).unwrap_or_default()
}

pub fn command(program: &str, args: &[&str], dir: Option<&Path>) -> Command {
    let mut c = Command::new(program);
    c.args(args).env("PATH", path()).stdin(Stdio::null()).stdout(Stdio::piped()).stderr(Stdio::piped()).kill_on_drop(true);
    if let Some(dir) = dir {
        c.current_dir(dir);
    }
    if let Ok(site) = Site::load() {
        for key in ["AWS_PROFILE", "AWS_REGION"] {
            if let Some(v) = site.env.get(key) {
                c.env(key, v);
            }
        }
    }
    c
}

/// Its output, or what it said when it failed.
pub async fn output(program: &str, args: &[&str], dir: Option<&Path>) -> Result<String> {
    let out = command(program, args, dir).output().await.map_err(|e| format!("{program}: {e}"))?;
    let text = String::from_utf8_lossy(&out.stdout).into_owned();
    if out.status.success() {
        return Ok(text);
    }
    let said = format!("{}\n{text}", String::from_utf8_lossy(&out.stderr));
    Err(format!("{program} {} failed: {}", args.first().unwrap_or(&""), said.trim()))
}

/// Runs it to the end, handing on each line as it comes.
pub async fn stream(program: &str, args: &[&str], dir: &Path, line: impl Fn(String)) -> Result<()> {
    async fn lines(from: impl AsyncRead + Unpin, line: &impl Fn(String)) {
        let mut lines = BufReader::new(from).lines();
        while let Ok(Some(l)) = lines.next_line().await {
            line(l);
        }
    }
    let mut child = command(program, args, Some(dir)).spawn().map_err(|e| format!("{program}: {e}"))?;
    let (out, err) = (child.stdout.take().unwrap(), child.stderr.take().unwrap());
    tokio::join!(lines(out, &line), lines(err, &line));
    let status = child.wait().await.map_err(|e| e.to_string())?;
    if status.success() { Ok(()) } else { Err(format!("{program} {} failed ({status})", args.first().unwrap_or(&""))) }
}
