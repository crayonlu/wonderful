package wfprovider

import "encoding/json"

// toolDescriptions documents built-in tools that only expose an input schema.
var toolDescriptions = map[string]string{
	"read":            "Read a text file from the workspace. Input: path (relative or absolute), optional offset/limit.",
	"write":           "Write (create or overwrite) a file in the workspace. Input: path, content.",
	"edit":            "Replace an exact string in a file. Input: path, old_string, new_string.",
	"run_shell":       "Run a shell command and return its stdout/stderr. Input: command, optional cwd, timeout_s.",
	"wait_job":        "Wait for a background shell job to finish.",
	"stop_job":        "Stop a running background shell job.",
	"ask_user":        "Ask the user a structured question (headless policy applies when no human is attached).",
	"todo":            "Manage the task list. Input: items with content and status.",
	"enter_plan_mode": "Enter plan mode to propose a plan before making changes.",
	"exit_plan_mode":  "Submit the current plan for approval.",
	"plan_status":     "Show current plan mode status.",
	"web_fetch":       "Fetch a web page and return readable markdown. Input: url.",
	"web_search":      "Search the web via a configured provider. Input: query.",
	"recall":          "Recall a previously spilled large tool output by token.",
	"memory":          "Read, propose or manage workspace memory.",
	"load_skill":      "Load the full body of a skill by name. Input: name.",
	"echo":            "Echo back text.",
}

func toolDescription(name string, schema json.RawMessage) string {
	var m struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(schema, &m); err == nil && m.Description != "" {
		return m.Description
	}
	if d, ok := toolDescriptions[name]; ok {
		return d
	}
	return "Tool " + name
}
