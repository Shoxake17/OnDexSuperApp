# Shaddiy QA — Windows ilovasini UI Automation orqali boshqarish (ONDEXECOSY-516).
# internal/shaddiy/windows.go chaqiradi. Har buyruq bitta JSON qator qaytaradi.
#   uia.ps1 dump -Title "OnDex Merchant"
#   uia.ps1 click -X 100 -Y 200          (kursor silliq suriladi — ekranda ko'rinadi)
#   uia.ps1 type -Text "salom"
#   uia.ps1 key -Key "{ESC}"
#   uia.ps1 launch -Exe "C:\...\ondex_merchant.exe"
#   uia.ps1 running -Name ondex_merchant
#   uia.ps1 shot -Title "OnDex Merchant" -Path C:\...\a.png
param(
    [Parameter(Position = 0)][string]$Cmd,
    [string]$Title = '', [int]$X = 0, [int]$Y = 0, [string]$Text = '', [string]$Key = '',
    [string]$Exe = '', [string]$Name = '', [string]$Path = ''
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms, System.Drawing
Add-Type -Namespace Shaddiy -Name Native -MemberDefinition @'
[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
[DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
[DllImport("user32.dll")] public static extern void mouse_event(uint f, uint dx, uint dy, uint d, System.UIntPtr e);
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(System.IntPtr h);
'@
[void][Shaddiy.Native]::SetProcessDPIAware()

function Out-Json($o) { $o | ConvertTo-Json -Compress -Depth 4 }

function Find-Window([string]$t) {
    $root = [System.Windows.Automation.AutomationElement]::RootElement
    $cond = [System.Windows.Automation.Condition]::TrueCondition
    foreach ($w in $root.FindAll([System.Windows.Automation.TreeScope]::Children, $cond)) {
        if ($w.Current.Name -like "*$t*") { return $w }
    }
    return $null
}

switch ($Cmd) {
    'dump' {
        $w = Find-Window $Title
        if (-not $w) { Out-Json @{ error = "oyna topilmadi: $Title" }; break }
        try { [void][Shaddiy.Native]::SetForegroundWindow([IntPtr]$w.Current.NativeWindowHandle) } catch {}
        $els = New-Object System.Collections.ArrayList
        $texts = New-Object System.Collections.ArrayList
        $all = $w.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
        foreach ($e in $all) {
            $c = $e.Current
            if ($c.IsOffscreen) { continue }
            $r = $c.BoundingRectangle
            if ($r.Width -lt 4 -or $r.Height -lt 4) { continue }
            $type = $c.ControlType.ProgrammaticName -replace '^ControlType\.', ''
            $name = ($c.Name -replace '\s+', ' ').Trim()
            if ($name) { [void]$texts.Add($name) }
            $click = $type -in @('Button', 'MenuItem', 'ListItem', 'TabItem', 'Hyperlink', 'CheckBox', 'RadioButton', 'ComboBox', 'TreeItem')
            $edit = $type -eq 'Edit'
            if (-not ($click -or $edit) -or -not $c.IsEnabled) { continue }
            [void]$els.Add(@{ label = $name; type = $type; id = $c.AutomationId; edit = $edit; pass = $c.IsPassword
                    x1 = [int]$r.Left; y1 = [int]$r.Top; x2 = [int]$r.Right; y2 = [int]$r.Bottom })
        }
        Out-Json @{ window = $w.Current.Name; elements = $els; texts = $texts }
    }
    'click' {
        $from = [System.Windows.Forms.Cursor]::Position
        $steps = 18
        for ($i = 1; $i -le $steps; $i++) {
            $t = $i / $steps; $e = 1 - [math]::Pow(1 - $t, 3)   # sekinlashib boruvchi (odamdek) harakat
            [void][Shaddiy.Native]::SetCursorPos([int]($from.X + ($X - $from.X) * $e), [int]($from.Y + ($Y - $from.Y) * $e))
            Start-Sleep -Milliseconds 12
        }
        Start-Sleep -Milliseconds 120
        [Shaddiy.Native]::mouse_event(0x0002, 0, 0, 0, [UIntPtr]::Zero)
        Start-Sleep -Milliseconds 60
        [Shaddiy.Native]::mouse_event(0x0004, 0, 0, 0, [UIntPtr]::Zero)
        Out-Json @{ ok = $true }
    }
    'type' {
        foreach ($ch in $Text.ToCharArray()) {
            $s = [string]$ch
            if ('+^%~(){}[]'.Contains($s)) { $s = '{' + $s + '}' }
            [System.Windows.Forms.SendKeys]::SendWait($s)
            Start-Sleep -Milliseconds 45
        }
        Out-Json @{ ok = $true }
    }
    'key' { [System.Windows.Forms.SendKeys]::SendWait($Key); Out-Json @{ ok = $true } }
    'launch' { Start-Process -FilePath $Exe | Out-Null; Out-Json @{ ok = $true } }
    'running' { Out-Json @{ running = [bool](Get-Process -Name $Name -ErrorAction SilentlyContinue) } }
    'shot' {
        $w = Find-Window $Title
        if (-not $w) { Out-Json @{ error = 'oyna topilmadi' }; break }
        $r = $w.Current.BoundingRectangle
        $bmp = New-Object System.Drawing.Bitmap ([int]$r.Width), ([int]$r.Height)
        $g = [System.Drawing.Graphics]::FromImage($bmp)
        $g.CopyFromScreen([int]$r.Left, [int]$r.Top, 0, 0, $bmp.Size)
        $bmp.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png)
        $g.Dispose(); $bmp.Dispose()
        Out-Json @{ ok = $true }
    }
    default { Out-Json @{ error = "noma'lum buyruq: $Cmd" } }
}
