use serde::{Deserialize, Serialize};
use serde_json::json;

/// Copy-pasteable MCP configuration snippets matching shared/contracts.ts `MCPSnippets`.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct MCPSnippets {
    pub binary_path: String,
    pub config_path: String,
    pub antigravity_json: String,
    pub claude_code_json: String,
    pub claude_code_cli: String,
    pub codex_toml: String,
}

fn escape_toml_basic_string(input: &str) -> String {
    input.replace('\\', "\\\\").replace('"', "\\\"")
}

fn escape_double_quoted_arg(input: &str) -> String {
    input.replace('"', "\\\"")
}

/// Build unified stdio MCP snippets for Antigravity, Claude Code, and Codex CLI
/// using the resolved local `agentpulse` binary path and `~/.agentpulse/config.json`.
pub fn build_mcp_snippets(binary_path: &str, config_path: &str) -> MCPSnippets {
    let bin = binary_path.trim();
    let cfg = config_path.trim();

    let json_payload = json!({
        "mcpServers": {
            "agentpulse": {
                "command": bin,
                "args": ["mcp", "--config", cfg]
            }
        }
    });

    let formatted_json = serde_json::to_string_pretty(&json_payload).unwrap_or_else(|_| {
        format!(
            "{{\n  \"mcpServers\": {{\n    \"agentpulse\": {{\n      \"command\": \"{}\",\n      \"args\": [\"mcp\", \"--config\", \"{}\"]\n    }}\n  }}\n}}",
            escape_toml_basic_string(bin),
            escape_toml_basic_string(cfg),
        )
    });

    let claude_code_cli = format!(
        "claude mcp add agentpulse -- \"{}\" mcp --config \"{}\"",
        escape_double_quoted_arg(bin),
        escape_double_quoted_arg(cfg),
    );

    let codex_toml = format!(
        "[mcp_servers.agentpulse]\ncommand = \"{}\"\nargs = [\"mcp\", \"--config\", \"{}\"]",
        escape_toml_basic_string(bin),
        escape_toml_basic_string(cfg),
    );

    MCPSnippets {
        binary_path: bin.to_string(),
        config_path: cfg.to_string(),
        antigravity_json: formatted_json.clone(),
        claude_code_json: formatted_json,
        claude_code_cli,
        codex_toml,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn builds_valid_windows_snippets() {
        let s = build_mcp_snippets(
            r"C:\Program Files\AgentPulse\agentpulse.exe",
            r"C:\Users\dev\.agentpulse\config.json",
        );
        let parsed: serde_json::Value = serde_json::from_str(&s.antigravity_json).unwrap();
        assert_eq!(
            parsed["mcpServers"]["agentpulse"]["command"],
            r"C:\Program Files\AgentPulse\agentpulse.exe"
        );
        assert!(s.codex_toml.contains(r"C:\\Program Files\\AgentPulse\\agentpulse.exe"));
        assert!(s.claude_code_cli.contains("claude mcp add agentpulse --"));
    }
}
