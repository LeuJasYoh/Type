# Type OCR helper. Runs under Windows PowerShell 5.1 via -EncodedCommand.
# Reads TYPE_OCR_MODE (recognize|languages), TYPE_OCR_IMAGE (file path) and TYPE_OCR_LANG (optional tag).
# Emits exactly one JSON object on stdout; exit code stays 0 and "ok" reports success.
# ASCII-only on purpose: all user-facing Chinese wording lives in the Go package.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

function Write-Result($obj) {
    [Console]::Out.WriteLine(($obj | ConvertTo-Json -Compress -Depth 6))
}
function Fail([string]$code, [string]$message, $extra) {
    $obj = @{ ok = $false; code = $code; error = $message }
    if ($null -ne $extra) {
        foreach ($k in $extra.Keys) { $obj[$k] = $extra[$k] }
    }
    Write-Result $obj
    exit 0
}
function Get-ErrorMessage($err) {
    $e = $err.Exception
    while ($null -ne $e -and ($e -is [System.Management.Automation.MethodInvocationException] -or $e -is [System.AggregateException] -or $e -is [System.Reflection.TargetInvocationException])) {
        if ($null -eq $e.InnerException) { break }
        $e = $e.InnerException
    }
    if ($null -eq $e) { return [string]$err }
    $msg = [string]$e.Message
    if ($e.HResult -ne 0) { $msg = $msg + ' (HRESULT 0x' + ('{0:X8}' -f $e.HResult) + ')' }
    return $msg
}

try {
    $mode = [string]$env:TYPE_OCR_MODE
    if ([string]::IsNullOrEmpty($mode)) { $mode = 'recognize' }
    $requested = [string]$env:TYPE_OCR_LANG

    try {
        Add-Type -AssemblyName System.Runtime.WindowsRuntime
        $null = [Windows.Media.Ocr.OcrEngine, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.BitmapDecoder, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.BitmapTransform, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.SoftwareBitmap, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.BitmapPixelFormat, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.BitmapAlphaMode, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.BitmapInterpolationMode, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.ExifOrientationMode, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Graphics.Imaging.ColorManagementMode, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Storage.StorageFile, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Storage.Streams.IRandomAccessStream, Windows.Foundation, ContentType=WindowsRuntime]
        $null = [Windows.Globalization.Language, Windows.Foundation, ContentType=WindowsRuntime]
    } catch {
        Fail 'ocr_unavailable' (Get-ErrorMessage $_) $null
    }

    $script:asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
    })[0]
    if ($null -eq $script:asTask) { Fail 'ocr_unavailable' 'WinRT AsTask bridge not found' $null }
    function Await($op, $type) {
        $task = $script:asTask.MakeGenericMethod($type).Invoke($null, @($op))
        $task.Wait(-1) | Out-Null
        return $task.Result
    }

    try {
        $available = @([Windows.Media.Ocr.OcrEngine]::AvailableRecognizerLanguages)
    } catch {
        Fail 'ocr_unavailable' (Get-ErrorMessage $_) $null
    }
    $availableTags = @()
    foreach ($l in $available) { $availableTags += [string]$l.LanguageTag }

    if ($mode -eq 'languages') {
        Write-Result @{ ok = $true; languages = @($availableTags) }
        exit 0
    }

    if ($available.Count -eq 0) {
        Fail 'no_language' 'no Windows OCR recognizer language is installed' @{ languages = @() }
    }

    $engine = $null
    if ($requested -ne '') {
        $match = $null
        foreach ($l in $available) {
            if ([string]::Equals([string]$l.LanguageTag, $requested, [StringComparison]::OrdinalIgnoreCase)) { $match = $l; break }
        }
        if ($null -ne $match) {
            try { $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($match) } catch { $engine = $null }
        }
        if ($null -eq $engine) {
            try {
                $reqLang = New-Object Windows.Globalization.Language $requested
                $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($reqLang)
            } catch { $engine = $null }
        }
        if ($null -eq $engine) {
            Fail 'language_not_installed' ('requested OCR language is not installed: ' + $requested) @{ requestedLanguage = $requested; languages = @($availableTags) }
        }
    } else {
        foreach ($tag in @('zh-Hans-CN', 'zh-Hans', 'zh-CN')) {
            try {
                $lang = New-Object Windows.Globalization.Language $tag
                $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($lang)
            } catch { $engine = $null }
            if ($null -ne $engine) { break }
        }
        if ($null -eq $engine) {
            foreach ($l in $available) {
                if ($l.LanguageTag -like 'zh-Hans*' -or $l.LanguageTag -like 'zh-CN*') {
                    try { $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($l) } catch { $engine = $null }
                    if ($null -ne $engine) { break }
                }
            }
        }
        if ($null -eq $engine) {
            try { $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages() } catch { $engine = $null }
        }
        if ($null -eq $engine) {
            foreach ($l in $available) {
                try { $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($l) } catch { $engine = $null }
                if ($null -ne $engine) { break }
            }
        }
        if ($null -eq $engine) { Fail 'no_language' 'no usable Windows OCR recognizer language' @{ languages = @($availableTags) } }
    }

    $imagePath = [string]$env:TYPE_OCR_IMAGE
    if ([string]::IsNullOrWhiteSpace($imagePath)) { Fail 'bad_request' 'TYPE_OCR_IMAGE is not set' $null }
    if (-not (Test-Path -LiteralPath $imagePath -PathType Leaf)) { Fail 'bad_request' ('image file not found: ' + $imagePath) $null }

    $stream = $null
    $bitmap = $null
    try {
        try {
            $file = Await ([Windows.Storage.StorageFile]::GetFileFromPathAsync($imagePath)) ([Windows.Storage.StorageFile])
            $stream = Await ($file.OpenAsync([Windows.Storage.FileAccessMode]::Read)) ([Windows.Storage.Streams.IRandomAccessStream])
        } catch {
            # Opening the temp file failed (permissions, security software, share
            # lock); this is not a corrupt image and must not be reported as one.
            Fail 'io_error' (Get-ErrorMessage $_) $null
        }
        try {
            $decoder = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
        } catch {
            Fail 'invalid_image' (Get-ErrorMessage $_) $null
        }

        $srcW = [int]$decoder.PixelWidth
        $srcH = [int]$decoder.PixelHeight
        $max = [int][Windows.Media.Ocr.OcrEngine]::MaxImageDimension
        $dstW = $srcW
        $dstH = $srcH
        $scaled = $false
        try {
            if ($max -gt 0 -and ($srcW -gt $max -or $srcH -gt $max)) {
                $ratio = [Math]::Min([double]$max / [double]$srcW, [double]$max / [double]$srcH)
                $dstW = [int][Math]::Max(1, [Math]::Floor([double]$srcW * $ratio))
                $dstH = [int][Math]::Max(1, [Math]::Floor([double]$srcH * $ratio))
                $transform = New-Object Windows.Graphics.Imaging.BitmapTransform
                $transform.ScaledWidth = [uint32]$dstW
                $transform.ScaledHeight = [uint32]$dstH
                $transform.InterpolationMode = [Windows.Graphics.Imaging.BitmapInterpolationMode]::Fant
                $bitmap = Await ($decoder.GetSoftwareBitmapAsync(
                    [Windows.Graphics.Imaging.BitmapPixelFormat]::Bgra8,
                    [Windows.Graphics.Imaging.BitmapAlphaMode]::Straight,
                    $transform,
                    [Windows.Graphics.Imaging.ExifOrientationMode]::RespectExifOrientation,
                    [Windows.Graphics.Imaging.ColorManagementMode]::DoNotColorManage)) ([Windows.Graphics.Imaging.SoftwareBitmap])
                $scaled = $true
            } else {
                $bitmap = Await ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
            }
        } catch {
            Fail 'recognize_failed' ('bitmap conversion failed: ' + (Get-ErrorMessage $_)) $null
        }
        $dstW = [int]$bitmap.PixelWidth
        $dstH = [int]$bitmap.PixelHeight

        try {
            $ocr = Await ($engine.RecognizeAsync($bitmap)) ([Windows.Media.Ocr.OcrResult])
        } catch {
            Fail 'recognize_failed' (Get-ErrorMessage $_) $null
        }

        $lines = @()
        foreach ($line in @($ocr.Lines)) {
            $words = @()
            foreach ($w in @($line.Words)) { $words += [string]$w.Text }
            # Vertical extent of this OCR line, used by Go to tell a wrapped line
            # (small gap) from a real paragraph gap (large gap). Windows OCR
            # never emits empty lines, so geometry is the only paragraph cue.
            $top = -1.0
            $bottom = -1.0
            foreach ($w in @($line.Words)) {
                $rect = $w.BoundingRect
                $wt = [double]$rect.Top
                $wb = [double]($rect.Top + $rect.Height)
                if ($top -lt 0 -or $wt -lt $top) { $top = $wt }
                if ($wb -gt $bottom) { $bottom = $wb }
            }
            $lines += @{ text = [string]$line.Text; words = @($words); top = $top; bottom = $bottom }
        }
        Write-Result @{
            ok = $true
            language = [string]$engine.RecognizerLanguage.LanguageTag
            languageName = [string]$engine.RecognizerLanguage.DisplayName
            requestedLanguage = $requested
            languages = @($availableTags)
            srcWidth = $srcW
            srcHeight = $srcH
            dstWidth = $dstW
            dstHeight = $dstH
            maxDimension = $max
            scaled = $scaled
            lines = @($lines)
        }
    } catch {
        Fail 'recognize_failed' (Get-ErrorMessage $_) $null
    } finally {
        if ($null -ne $bitmap) { try { $bitmap.Dispose() } catch { } }
        if ($null -ne $stream) { try { $stream.Dispose() } catch { } }
    }
} catch {
    Fail 'ocr_failed' (Get-ErrorMessage $_) $null
}
