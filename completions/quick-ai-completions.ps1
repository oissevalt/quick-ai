# quick-ai PowerShell completion
# Load by dot-sourcing from $PROFILE:  . /path/to/quick-ai-completions.ps1

Register-ArgumentCompleter -Native -CommandName quick-ai, quick-ai.exe -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)

    $valueOpts = '-i', '--input', '-e', '--env', '--config', '-m', '--model', '-p', '--parameters'
    $fileOpts  = '-i', '--input', '-e', '--env', '--config'

    $options = [ordered]@{
        '--input'          = 'Read specified file as input'
        '--env'            = 'Environment file path'
        '--config'         = 'Config file path'
        '--model'          = 'Specify the model for this request'
        '--parameters'     = "Override model parameters in TOML, e.g. 'temperature = 0.2'"
        '--quiet'          = 'Print only errors; cancels all -v'
        '--verbose'        = 'Print more information'
        '-vv'              = 'Also print the final prompt'
        '-vvv'             = 'Also print HTTP details'
        '--default-config' = 'Print the bundled default config.toml and exit'
        '--list-templates' = 'Print the template names in the config and exit'
        '--version'        = 'Print the version and exit'
        '--help'           = 'Show the help message'
    }

    function New-Result($text, $tip, $type = 'ParameterValue') {
        [System.Management.Automation.CompletionResult]::new($text, $text, $type, $tip)
    }

    # Walk the words before the cursor (skip the command name itself)
    $prev = $commandAst.CommandElements |
        Select-Object -Skip 1 |
        Where-Object { $_.Extent.EndOffset -lt $cursorPosition } |
        ForEach-Object { $_.Extent.Text }

    $expectValue = $null
    $afterDashDash = $false
    $positional = 0
    $configPath = $null

    foreach ($t in $prev) {
        if ($expectValue) {
            if ($expectValue -eq '--config') { $configPath = $t }
            $expectValue = $null
            continue
        }
        if (-not $afterDashDash) {
            if ($t -eq '--') { $afterDashDash = $true; continue }
            if ($t -like '--config=*') { $configPath = $t.Substring(9); continue }
            if ($valueOpts -contains $t) { $expectValue = $t; continue }
            if ($t -like '-*') { continue }
        }
        $positional++
    }

    # 1. Value for the previous option:  -i <TAB>
    if ($expectValue) {
        if ($fileOpts -contains $expectValue) {
            return [System.Management.Automation.CompletionCompleters]::CompleteFilename($wordToComplete)
        }
        return   # --model / --parameters: nothing sensible to suggest
    }

    if (-not $afterDashDash) {
        # 2. Attached form:  --input=<TAB>
        if ($wordToComplete -like '--*=*') {
            $name, $value = $wordToComplete -split '=', 2
            if ($fileOpts -contains $name) {
                return [System.Management.Automation.CompletionCompleters]::CompleteFilename($value) |
                    ForEach-Object {
                        [System.Management.Automation.CompletionResult]::new(
                            "$name=$($_.CompletionText)", $_.ListItemText, $_.ResultType, $_.ToolTip)
                    }
            }
            return
        }

        # 3. Options:  -<TAB>
        if ($wordToComplete -like '-*') {
            return $options.GetEnumerator() |
                Where-Object { $_.Key -like "$wordToComplete*" } |
                ForEach-Object { New-Result $_.Key $_.Value 'ParameterName' }
        }
    }

    # 4. First positional = TEMPLATE
    if ($positional -eq 0) {
        $cliArgs = @('--list-templates')
        if ($configPath) { $cliArgs += "--config=$configPath" }
        $templates = (& quick-ai @cliArgs 2>$null) -split ',' | Where-Object { $_ }
        return $templates |
            Where-Object { $_ -like "$wordToComplete*" } |
            ForEach-Object { New-Result $_ 'Template' }
    }

    # 5. INPUT: free text, let PowerShell fall back to its default (file paths)
}