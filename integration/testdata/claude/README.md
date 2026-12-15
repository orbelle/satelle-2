Recorded Claude Code hook inputs, in the shapes documented at https://code.claude.com/docs/en/hooks
(common fields session_id, transcript_path, cwd, permission_mode, hook_event_name; PreToolUse adds tool_name,
tool_input, tool_use_id). __CWD__ is replaced by the test repository. pre_repl.json is Claude Code Mode: tool_name
REPL with the JavaScript source in tool_input.code; that field is read from the Code Mode documentation and must be
confirmed per Claude Code version by doctor --live.
