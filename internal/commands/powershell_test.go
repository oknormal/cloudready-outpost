package commands

import (
	"encoding/base64"
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func encoded(text string) string {
	data := []byte{}
	for _, c := range utf16.Encode([]rune(text)) {
		data = binary.LittleEndian.AppendUint16(data, c)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func TestLookPowerShell(t *testing.T) {
	defer func(was bool) { onWindows = was }(onWindows)
	onWindows = true
	for command, want := range map[string]string{
		"git push":                  "push",
		"git push origin HEAD:main": "push",
		"git.exe push":              "push",
		"GIT.EXE push":              "push",
		"& git push":                "push",
		`& "git" push`:              "push",
		`& "C:\Program Files\Git\cmd\git.exe" push origin main`: "push",
		`& 'C:\Program Files\Git\cmd\git.exe' push`:             "push",
		`& "$env:ProgramFiles\Git\cmd\git.exe" push`:            "push",
		`& ${env:ProgramFiles}\Git\cmd\git.exe push`:            "push",
		"g`it pu`sh":                                  "push",
		"git `\n  push":                               "push",
		"git pu`sh origin main":                       "push",
		`git "push"`:                                  "push",
		"git ‘push’":                                  "push",
		"git status; git push":                        "push read",
		"git status\r\ngit push":                      "push read",
		"git add . && git push":                       "push work",
		"git fetch || git push":                       "push read",
		"if ($?) { git push }":                        "push",
		"if ($LASTEXITCODE -eq 0) {git push}":         "push",
		"foreach ($b in $all) { git push origin $b }": "push",
		"try { git push } catch { Write-Host no }":    "push other",
		"$out = git push 2>&1":                        "push",
		"$out=git push":                               "push",
		"[string] $out = git push":                    "push",
		"$x = @{a = git push}":                        "push",
		"(git push)":                                  "push",
		"$(git push)":                                 "push",
		`Write-Output "x $(git push) y"`:              "push other",
		"@\"\n$(git push)\n\"@":                       "push",
		"git --% push origin main":                    "push",
		"git -c alias.x=push x":                       "push other",
		"Invoke-Expression 'git push'":                "push other",
		`iex "git push"`:                              "push other",
		"Invoke-Command -ScriptBlock { git push }":    "push other",
		"Start-Process git -ArgumentList 'push','origin','main'":                                   "push other",
		"Start-Process git 'push origin main' -NoNewWindow -Wait":                                  "push other",
		`Start-Process -FilePath "git" -ArgumentList "push origin main" -WorkingDirectory C:\shop`: "push other",
		"Start-Process git -WorkingDirectory C:\\shop -ArgumentList push":                          "push other",
		"saps git push":                                     "push other",
		`cmd /c "git push"`:                                 "push other",
		"cmd.exe /d /s /c git push":                         "push other",
		`cmd /c "cd x && git push"`:                         "push read other",
		`cmd /c "g^it pu^sh"`:                               "push other",
		`cmd /c start "" git push`:                          "push other",
		`powershell -Command "git push"`:                    "push other",
		`pwsh -NoProfile -c "git push"`:                     "push other",
		"pwsh -ExecutionPolicy Bypass -Command git push":    "push other",
		"powershell -EncodedCommand " + encoded("git push"): "push other",
		"pwsh -e " + encoded("npm publish"):                 "deploy other",
		"wsl git push":                                      "push other",
		"gh pr create --title x":                            "pr",
		"gh.exe pr merge 3 --squash":                        "merge",
		`& "C:\Program Files\GitHub CLI\gh.exe" pr merge 3`: "merge",
		"gh workflow run release.yml":                       "deploy other",

		"npm run deploy":                          "deploy other",
		"npm.cmd run deploy":                      "deploy other",
		"npx.cmd cdk deploy":                      "deploy other",
		"NPM publish":                             "deploy other",
		`.\deploy.ps1`:                            "deploy other",
		`& .\scripts\deploy.ps1`:                  "deploy other",
		`. .\deploy.ps1`:                          "deploy other",
		`pwsh -File deploy.ps1`:                   "deploy other",
		"$env:AWS_PROFILE = 'x'; terraform apply": "deploy other",
		"Publish-Module -Name x":                  "deploy other",
		"Publish-AzWebApp":                        "deploy other",
		"New-AzResourceGroupDeployment -Name x":   "deploy other",
		"kubectl apply -f x.yaml":                 "deploy other",
		"aws s3 sync dist s3://shop":              "deploy other",
		"vercel --prod":                           "deploy other",

		// What only looks like one
		"git commit -m \"Fix deploy and git push\"":         "commit",
		"git commit -m \"say `\"git push`\" later\"":        "commit",
		"git commit -m @'\nDon't git push\nnpm publish\n'@": "commit",
		"git commit -m 'it''s; git push'":                   "commit",
		"# git push":                                        "",
		"<# git push #> git status":                         "read",
		"git status # then git push":                        "read",
		"echo git push":                                     "read",
		"echo 'a; git push'":                                "read",
		"cat deploy.ps1":                                    "read",
		"git log --oneline":                                 "read",
		"git log 2>&1":                                      "read",
		"git log 2>$null":                                   "read",
		"git log > log.txt":                                 "read other",
		"git log $x":                                        "other",
		"echo x >> notes.txt":                               "read other",
		"Get-Content x":                                     "other",
		"npm test":                                          "other",
		"$x = 'git push'":                                   "",
		"$env:CI = 'true'":                                  "other",
		"$x.Delete()":                                       "other",
		"[IO.File]::Delete('a')":                            "other",
		"& $tool push":                                      "other",
	} {
		if got := LookPowerShell(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
}

// An expression can run anything in PowerShell, and a variable of a drive is a function or a file.
func TestExpressionsOfPowerShell(t *testing.T) {
	for command, want := range map[string]string{
		"$null -eq $ExecutionContext.InvokeCommand.InvokeScript('python x.py')":         "other",
		"1 -eq $ExecutionContext.InvokeCommand.InvokeScript('python x.py')":             "other",
		"'a' -replace 'a', $ExecutionContext.InvokeCommand.InvokeScript('python x.py')": "other",
		"$null -eq $ExecutionContext.InvokeCommand.\"InvokeScript\"('python x.py')":     "other",
		"$null -eq [Diagnostics.Process]::Start('python','x.py')":                       "other",
		"echo $ExecutionContext.InvokeCommand.InvokeScript('python x.py')":              "read other",
		"$null -eq $ExecutionContext.InvokeCommand.InvokeScript('git push')":            "push other",
		"$ExecutionContext.InvokeCommand | % 'InvokeScript' 'python x.py'":              "other",
		"$x -eq (& python x.py)":                    "other",
		"$x = $y = python x.py":                     "other",
		"$a[$(python x.py)]":                        "other",
		"\"$(python x.py)\"":                        "other",
		"foreach ($f in python x.py) { $f }":        "other",
		"$alias:git = '.\\x.ps1'":                   "other",
		"$function:git = 'python x.py'":             "other",
		"$function:git = 'python x.py'; git log":    "read other",
		"${function:git} = 'python x.py'; git log":  "read other",
		"${C:.git\\config} = $x":                    "other",
		"$env:GIT_PAGER = 'python x.py'; git log":   "read other",
		"python = x.py":                             "other",
		"git log\rpython x.py":                      "read other",
		"git log\u2028python x.py":                  "read other",
		"git log $x.y":                              "other",
		"git log \"$x\"":                            "other",
		"git log \"$('--output=x')\"":               "other",
		"git log $('--output=x')":                   "other",
		"git log @('--output=x')":                   "other",
		"git log ('--output=x')":                    "other",
		"git log ('--out' + 'put=x')":               "other",
		"git fetch ('--upload-pack=./x.sh','.')":    "other",
		"git fetch \"$('--upload-pack=./x.sh')\" x": "other",
		"git log --format=\"%h $x\"":                "read",

		"$x -eq 0":                           "",
		"$x -ne $null -and $y -notmatch 'a'": "",
		"-not $x":                            "",
		"!$x":                                "",
		"$a = 'b'":                           "",
		"$global:a = 1":                      "",
		"$a = $env:PATH":                     "",
		"$a = @{b = 1}":                      "",
		"$a = 'b', 'c'":                      "",
		"$a = \"$b c\"":                      "",
		"if ($x) { git status }":             "read",
		"if ($LASTEXITCODE -ne 0) { git status }": "read",
		"if ($a.Count -gt 1) { git status }":      "read",
		"foreach ($i in $all) { git add $i }":     "work",
		"foreach ($i in 1..3) { git status }":     "read",
		"foreach ($i in 'a', 'b') { git status }": "read",
		"while (-not $done) { git status }":       "read",
	} {
		if got := LookPowerShell(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
}

// What is started in a way that can't be read, and what cmd.exe gets.
func TestHiddenInPowerShell(t *testing.T) {
	for command, want := range map[string]string{
		"'git push origin main' | iex":                   "push other",
		"Write-Output 'npm publish' | Invoke-Expression": "deploy other",
		"$c = 'git push'; iex $c":                        "push other",
		"$c = 'git '; $c += 'push'; iex $c":              "other",
		"$g = \"git\"; & $g push":                        "push",
		"$g = 'git'; $g = 'npm'; & $g push":              "push other",
		"foreach ($g in 'git', 'gh') { & $g push }":      "push other",
		"&('git') push":                                  "push",
		"& ( \"git\" ) push origin main":                 "push",
		"&(Get-Command git) push":                        "push other",
		"Set-Alias g git; g push":                        "push other",
		"function p { git $args }; p push":               "push other",
		"& ([scriptblock]::Create('git push'))":          "push other",
		"'git push' | cmd":                               "push other",
		"'git push' | pwsh -Command -":                   "push other",
		"cmd /q/c git push":                              "push other",
		"cmd/c git push":                                 "push other",
		"cmd.exe/c git push":                             "push other",
		"cmd /cgit push":                                 "push other",
		"cmd /v:on /c git push":                          "push other",
		"cmd /k git push":                                "push other",
		"cmd /c \"@git push\"":                           "push other",
		"cmd /c \"if 1==1 git push\"":                    "push other",
		"cmd /c \"if exist package.json npm publish\"":   "deploy other",
		"cmd /c \"if not errorlevel 1 npm publish\"":     "deploy other",
		"cmd /c \"for %i in (a b) do npm publish %i\"":   "deploy other",
		"npx.ps1 cdk deploy":                             "deploy other",
		"npx wrangler@latest deploy":                     "deploy other",
		"dotnet nuget push x.nupkg":                      "deploy other",
		"nuget push x.nupkg":                             "deploy other",
		"Write-S3Object -BucketName x -File y":           "deploy other",

		"& $tool test":                           "other",
		"& $tool build; git commit -m 'say why'": "commit other",
		"iex $c":                                 "other",
		"'git status' | cmd":                     "other",
		"$x.Invoke()":                            "other",
		"cmd /c \"if exist a.txt del a.txt\"":    "other",
		"cmd /c echo git push":                   "read other",
	} {
		if got := LookPowerShell(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
}

// Git Bash runs these on Windows too.
func TestLookFromBashOnWindows(t *testing.T) {
	defer func(was bool) { onWindows = was }(onWindows)
	onWindows = true
	for command, want := range map[string]string{
		`cmd //c "git push"`:                      "push other",
		`cmd.exe /c git push`:                     "push other",
		`powershell.exe -Command "git push"`:      "push other",
		`pwsh -c 'npm publish'`:                   "deploy other",
		`"C:\Program Files\Git\cmd\git.exe" push`: "push",
		"npm.cmd publish":                         "deploy other",
		"winpty git push":                         "push other",
	} {
		if got := Look(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
}

// Nothing of any of these may make it stop or panic.
func FuzzLookPowerShell(f *testing.F) {
	for _, s := range []string{"git push", "'", `"$(`, "@'\n", "@\"\n$(\n\"@", "`", "<#", "${", "> ", "& ", "$x +=", "cmd /c", "pwsh -e", "start", "$(\")", "&(", "@{a = ", "cmd/", "'x' | iex", "$a.b("} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) { LookEither(text) })
}
