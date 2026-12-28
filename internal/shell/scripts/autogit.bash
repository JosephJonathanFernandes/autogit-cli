# AutoGit RepoMemory — Bash integration hook (preview / prepared)
# Managed by `autogit memory install-shell --shell bash`. Safe to source multiple times.

if [ -z "${_AUTOGIT_MEMORY_BASH_LOADED:-}" ]; then
    _AUTOGIT_MEMORY_BASH_LOADED=1
    _AUTOGIT_BINARY='__AUTOGIT_BINARY__'
    _AUTOGIT_SESSION_ID="${_AUTOGIT_SESSION_ID:-bash-$$-$(date +%s)}"
    _AUTOGIT_LAST_HISTNUM=""
    _AUTOGIT_IN_PROMPT=0
fi

_autogit_in_git_repo() {
    local dir="$1"
    while [ -n "$dir" ] && [ "$dir" != "/" ]; do
        if [ -e "$dir/.git" ]; then
            return 0
        fi
        dir="$(dirname "$dir")"
    done
    return 1
}

_autogit_precmd_bash() {
    local exit_code=$?
    if [ "${_AUTOGIT_IN_PROMPT:-0}" -eq 1 ] || [ "${AUTOGIT_MEMORY_DISABLED:-0}" = "1" ]; then
        return $exit_code
    fi
    _AUTOGIT_IN_PROMPT=1

    local entry histnum cmd_text b64
    entry="$(HISTTIMEFORMAT= history 1 2>/dev/null)" || { _AUTOGIT_IN_PROMPT=0; return $exit_code; }
    histnum="$(printf '%s' "$entry" | sed -E 's/^[[:space:]]*([0-9]+).*/\1/')"
    if [ -n "$histnum" ] && [ "$histnum" != "${_AUTOGIT_LAST_HISTNUM:-}" ]; then
        _AUTOGIT_LAST_HISTNUM="$histnum"
        cmd_text="$(printf '%s' "$entry" | sed -E 's/^[[:space:]]*[0-9]+[[:space:]]*//')"
        case "$cmd_text" in
            ""|*autogit\ memory*|*autogit.exe\ memory*)
                ;;
            *)
                if _autogit_in_git_repo "$PWD"; then
                    b64="$(printf '%s' "$cmd_text" | base64 | tr -d '\n' 2>/dev/null)"
                    if [ -n "$b64" ]; then
                        ("$_AUTOGIT_BINARY" memory capture \
                            --cwd "$PWD" \
                            --command-b64 "$b64" \
                            --exit-code "$exit_code" \
                            --session-id "$_AUTOGIT_SESSION_ID" \
                            --shell bash \
                            --source bash-hook >/dev/null 2>&1 &)
                    fi
                fi
                ;;
        esac
    fi

    _AUTOGIT_IN_PROMPT=0
    return $exit_code
}

case ";${PROMPT_COMMAND:-};" in
    *";_autogit_precmd_bash;"*) ;;
    *) PROMPT_COMMAND="_autogit_precmd_bash${PROMPT_COMMAND:+;${PROMPT_COMMAND}}" ;;
esac
