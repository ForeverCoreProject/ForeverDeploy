//! What an administrator does to the players of the realm the website manages, as the worldserver's own commands
//! (ForeverCore cs_server.cpp, cs_message.cpp, cs_misc.cpp, cs_ban.cpp). Each is built here from checked values: the
//! page never sends a command.

use crate::site::Result;
use serde::Deserialize;

#[derive(Debug, Deserialize)]
#[serde(tag = "do", rename_all = "snake_case")]
pub enum Order {
    Announce { text: String },
    Kick { player: String, reason: String },
    /// Bans the account the character is on. `duration`: "1d", "7d", "30d" or "-1", for good.
    Ban { player: String, duration: String, reason: String },
    Unban { player: String },
    /// The server counts down in everyone's chat, saves them, and ends; its container then starts it again.
    Restart { minutes: u32, reason: String },
    CancelRestart,
}

impl Order {
    pub fn command(&self) -> Result<String> {
        Ok(match self {
            Order::Announce { text } => format!("announce {}", line(text, "Write a message first.")?),
            Order::Kick { player, reason } => format!("kick {} {}", name(player)?, line(reason, "Give a reason.")?),
            Order::Ban { player, duration, reason } => {
                if !["1d", "7d", "30d", "-1"].contains(&duration.as_str()) {
                    return Err("Unknown duration.".into());
                }
                format!("ban playeraccount {} {duration} {}", name(player)?, line(reason, "Give a reason.")?)
            }
            Order::Unban { player } => format!("unban playeraccount {}", name(player)?),
            Order::Restart { minutes, reason } => {
                if !(1..=120).contains(minutes) {
                    return Err("Between 1 and 120 minutes.".into());
                }
                let reason = line(reason, "Give a reason.")?;
                // the server takes a number in front of the reason for its exit code
                if reason.starts_with(|c: char| c.is_ascii_digit() || c == '-') {
                    return Err("Start the reason with a word.".into());
                }
                format!("server restart {} {reason}", minutes * 60)
            }
            Order::CancelRestart => "server restart cancel".into(),
        })
    }
}

/// One line of text as the chat takes it: a control character could end the command, "|" starts the client's markup.
fn line(text: &str, missing: &str) -> Result<String> {
    let text = text.trim();
    if text.is_empty() {
        return Err(missing.into());
    }
    if text.chars().count() > 150 || text.len() > 200 {
        return Err("That is too long: up to 150 letters.".into());
    }
    if text.chars().any(|c| c.is_control() || c == '|') {
        return Err("Only plain text on one line.".into());
    }
    Ok(text.into())
}

fn name(player: &str) -> Result<&str> {
    let player = player.trim();
    let fits = (2..=12).contains(&player.chars().count()) && player.chars().all(char::is_alphabetic);
    fits.then_some(player).ok_or_else(|| "That is not a character's name.".into())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn order(json: &str) -> Result<String> {
        serde_json::from_str::<Order>(json).map_err(|e| e.to_string())?.command()
    }

    #[test]
    fn commands() {
        let says = |json: &str| order(json).unwrap();
        assert_eq!(says(r#"{"do":"announce","text":" Restart in 5 minutes "}"#), "announce Restart in 5 minutes");
        assert_eq!(says(r#"{"do":"kick","player":"Arthas","reason":"stuck"}"#), "kick Arthas stuck");
        assert_eq!(says(r#"{"do":"ban","player":"Élune","duration":"7d","reason":"gold selling"}"#), "ban playeraccount Élune 7d gold selling");
        assert_eq!(says(r#"{"do":"unban","player":"Arthas"}"#), "unban playeraccount Arthas");
        assert_eq!(says(r#"{"do":"restart","minutes":5,"reason":"new version"}"#), "server restart 300 new version");
        assert_eq!(says(r#"{"do":"cancel_restart"}"#), "server restart cancel");
    }

    #[test]
    fn nothing_else_gets_in() {
        for bad in [
            r#"{"do":"announce","text":"a\nserver exit"}"#,
            r#"{"do":"announce","text":"|cffff0000red"}"#,
            r#"{"do":"announce","text":"  "}"#,
            r#"{"do":"kick","player":"Arthas x","reason":"y"}"#,
            r#"{"do":"kick","player":"","reason":"y"}"#,
            r#"{"do":"kick","player":"Arthas","reason":""}"#,
            r#"{"do":"ban","player":"Arthas","duration":"0","reason":"y"}"#,
            r#"{"do":"restart","minutes":0,"reason":"y"}"#,
            r#"{"do":"restart","minutes":5,"reason":"0 new version"}"#,
            r#"{"do":"server exit"}"#,
        ] {
            assert!(order(bad).is_err(), "{bad}");
        }
        assert!(Order::Announce { text: "é".repeat(150) }.command().is_err(), "the server counts bytes");
    }
}
