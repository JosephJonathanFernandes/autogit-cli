# AutoGit RepoMemory — Zsh integration hook (preview / prepared)
# Managed by `autogit memory install-shell --shell zsh`. Safe to source multiple times.

if [[ -z "${_AUTOGIT_MEMORY_ZSH_LOADED:-}" ]]; then
    _AUTOGIT_MEMORY_ZSH_LOADED=1
    _AUTOGIT_BINARY='__AUTOGIT_BINARY__'
    _AUTOGIT_SESSION_ID="${_AUTOGIT_SESSION_ID:-zsh-$$-$(date +%s)}"
    _AUTOGIT_LAST_HISTNUM=""
    _AUTOGIT_IN_PROMPT=0
fi

_autogit_in_git_repo() {
    local dir="$1"
    while [[ -n "$dir" && "$dir" != "/" ]]; do
        if [[ -e "$dir/.git" ]]; then
            return 0
        fi
        dir="${dir:h}"
    done
    return 1
}

_autogit_precmd_zsh() {
    local exit_code=$?
    if [[ "${_AUTOGIT_IN_PROMPT:-0}" -eq 1 || "${AUTOGIT_MEMORY_DISABLED:-0}" == "1" ]]; then
        return $exit_code
    fi
    _AUTOGIT_IN_PROMPT=1

    local last_num cmd_text b64
    last_num="${HISTCMD:-0}"
    if [[ "$last_num" != "${_AUTOGIT_LAST_HISTNUM:-}" ]]; then
        _AUTOGIT_LAST_HISTNUM="$last_num"
        cmd_text="$(fc -ln -1 2>/dev/null)"
        cmd_text="${cmd_text#"${cmd_text%%[![:space:]]*}"}"
        case "$cmd_text" in
            ""|*autogit\ memory*|*autogit.exe\ memory*)
                ;;
            *)
                if _autogit_in_git_repo "$PWD"; then
                    b64="$(printf '%s' "$cmd_text" | base64 | tr -d '\n' 2>/dev/null)"
                    if [[ -n "$b64" ]]; then
                        ("$_AUTOGIT_BINARY" memory capture \
                            --cwd "$PWD" \
                            --command-b64 "$b64" \
                            --exit-code "$exit_code" \
                            --session-id "$_AUTOGIT_SESSION_ID" \
                            --shell zsh \
                            --source zsh-hook >/dev/null 2>&1 &)
                    fi
                fi
                ;;
        esac
    fi

    _AUTOGIT_IN_PROMPT=0
    return $exit_code
}

autoload -Uz add-zsh-hook 2>/dev/null && add-zsh-hook precmd _autogit_precmd_zsh
