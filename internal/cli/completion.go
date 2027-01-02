package cli

import (
	"fmt"
	"io"
	"strings"
)

var topLevelCommands = []string{
	"init", "start", "stop", "pause", "resume", "status", "run",
	"undo", "sync", "history", "diff", "logs", "stats", "config", "ignore",
	"doctor", "repos", "dashboard", "memory", "completion", "version", "help",
}

var memorySubcommands = []string{
	"recent", "failed", "search", "top", "stats", "repos", "show", "pick",
	"pin", "unpin", "pins", "sessions", "branches", "insights", "trends",
	"compact", "overview", "privacy-test", "gc", "clear", "export",
	"import", "relocate", "workflows", "pause", "resume", "prune", "check",
	"install-shell", "uninstall-shell", "shell-status", "help",
}

var workflowActions = []string{
	"discover", "list", "show", "export", "create", "rename", "delete", "help",
}

var reposActions = []string{
	"add", "remove", "list", "start-all", "stop-all",
}

func cmdCompletion(args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: autogit completion <powershell|bash|zsh>")
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "powershell", "pwsh":
		_, err := io.WriteString(stdout, powerShellCompletionScript())
		return err
	case "bash":
		_, err := io.WriteString(stdout, bashCompletionScript())
		return err
	case "zsh":
		_, err := io.WriteString(stdout, zshCompletionScript())
		return err
	default:
		return fmt.Errorf("unsupported shell %q (expected powershell, bash, or zsh)", args[0])
	}
}

func quotePSList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = "'" + s + "'"
	}
	return strings.Join(quoted, ", ")
}

func powerShellCompletionScript() string {
	return fmt.Sprintf(`# PowerShell tab completion for autogit
# Load in your session or profile with:
#   autogit completion powershell | Out-String | Invoke-Expression

Register-ArgumentCompleter -Native -CommandName autogit,autogit.exe -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $elements = $commandAst.CommandElements
    $top = @(%s)
    $mem = @(%s)
    $wf = @(%s)
    $repos = @(%s)
    $shells = @('powershell', 'bash', 'zsh')

    $count = $elements.Count
    if ($count -eq 1 -or ($count -eq 2 -and $wordToComplete -ne '')) {
        $top | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
            [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
        }
        return
    }

    $cmd = $elements[1].Value
    if ($cmd -eq 'memory') {
        if ($count -eq 2 -or ($count -eq 3 -and $wordToComplete -ne '')) {
            $mem | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
                [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
            }
            return
        }
        $sub = $elements[2].Value
        if ($sub -eq 'workflows' -or $sub -eq 'workflow') {
            $wf | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
                [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
            }
        }
    } elseif ($cmd -eq 'repos') {
        $repos | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
            [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
        }
    } elseif ($cmd -eq 'completion') {
        $shells | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
            [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
        }
    }
}
`, quotePSList(topLevelCommands), quotePSList(memorySubcommands), quotePSList(workflowActions), quotePSList(reposActions))
}

func bashCompletionScript() string {
	return fmt.Sprintf(`# Bash tab completion for autogit
# Load with: eval "$(autogit completion bash)"

_autogit_completions() {
    local cur prev words
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    if [ "$COMP_CWORD" -eq 1 ]; then
        COMPREPLY=( $(compgen -W "%s" -- "$cur") )
        return 0
    fi

    case "${COMP_WORDS[1]}" in
        memory)
            if [ "$COMP_CWORD" -eq 2 ]; then
                COMPREPLY=( $(compgen -W "%s" -- "$cur") )
            elif [ "$prev" = "workflows" ] || [ "$prev" = "workflow" ]; then
                COMPREPLY=( $(compgen -W "%s" -- "$cur") )
            fi
            ;;
        repos)
            COMPREPLY=( $(compgen -W "%s" -- "$cur") )
            ;;
        completion)
            COMPREPLY=( $(compgen -W "powershell bash zsh" -- "$cur") )
            ;;
    esac
}
complete -F _autogit_completions autogit
`, strings.Join(topLevelCommands, " "), strings.Join(memorySubcommands, " "), strings.Join(workflowActions, " "), strings.Join(reposActions, " "))
}

func zshCompletionScript() string {
	return fmt.Sprintf(`#compdef autogit
# Zsh tab completion for autogit
# Load with: eval "$(autogit completion zsh)"

_autogit() {
    local -a top mem wf repos shells
    top=(%s)
    mem=(%s)
    wf=(%s)
    repos=(%s)
    shells=(powershell bash zsh)

    if (( CURRENT == 2 )); then
        compadd -a top
        return
    fi

    case "${words[2]}" in
        memory)
            if (( CURRENT == 3 )); then
                compadd -a mem
            elif [[ "${words[3]}" == "workflows" || "${words[3]}" == "workflow" ]]; then
                compadd -a wf
            fi
            ;;
        repos)
            compadd -a repos
            ;;
        completion)
            compadd -a shells
            ;;
    esac
}
compdef _autogit autogit
`, strings.Join(topLevelCommands, " "), strings.Join(memorySubcommands, " "), strings.Join(workflowActions, " "), strings.Join(reposActions, " "))
}
