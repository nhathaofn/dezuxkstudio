param([int[]]$Widths = @(1280,1920,3840),[string]$Report,[int]$Seconds=12,[string]$InputVideo,[string]$Fixture,[string]$WorkRoot)
$ErrorActionPreference="Stop"
if ($Seconds -lt 5 -or $Seconds -gt 28800) {throw "Invalid duration"}
$repo=Split-Path $PSScriptRoot
$dir=Join-Path $env:TEMP ("dezuxk-preview-"+[guid]::NewGuid())
if($WorkRoot){$dir=Join-Path $WorkRoot "preview"}
New-Item -ItemType Directory -Path $dir | Out-Null
Write-Output "Output $dir"
$previousSeconds=$env:DZX_PREVIEW_SECONDS
Push-Location $repo
try {
    $exe=Join-Path $dir "bench.exe"
    go build -tags "desktop,production" -ldflags "-H windowsgui" -o $exe ./cmd/previewbench
    if ($LASTEXITCODE) {throw "Go build failed"}
    Set-Location frontend
    node scripts/build-preview-benchmark.mjs (Join-Path $dir 'bench.js') $Fixture
    if ($LASTEXITCODE) {throw "Vite build failed"}
    $env:DZX_PREVIEW_SECONDS="$Seconds"
    $results=foreach ($width in $Widths) {
        $sessionStart=Get-Date
        $p=Start-Process -FilePath $exe -WindowStyle Hidden -ArgumentList @(('"{0}"' -f $dir),$width) -PassThru
        $encode=$null
        try {
            if($InputVideo -and $width -eq 1920){
                $encode=Start-Process ffmpeg.exe -WindowStyle Hidden -ArgumentList @('-nostdin','-v','error','-stream_loop','-1','-re','-i',('"'+$InputVideo+'"'),'-t',"$Seconds",'-c:v','libx264','-preset','veryfast','-f','null','-') -PassThru
            }
            $usage=@()
            $samples=@()
            while(!$p.HasExited -and ((Get-Date)-$sessionStart).TotalSeconds -lt ($Seconds+45)){
                $procs=@(Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" | Where-Object {$_.CommandLine -like "*$dir*"})
                $cpu=(Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'").PercentProcessorTime
                $os=Get-CimInstance Win32_OperatingSystem
                $ram=100*(1-$os.FreePhysicalMemory/$os.TotalVisibleMemorySize)
                if($procs.Count){
                    $gpuLoad=0
                    foreach($engine in (Get-Counter '\GPU Engine(*)\Utilization Percentage' -ErrorAction SilentlyContinue).CounterSamples){
                        if ($engine.InstanceName -match '^pid_(\d+)_' -and $procs.ProcessId -contains [int]$Matches[1]){$gpuLoad=[math]::Max([double]$gpuLoad,$engine.CookedValue)}
                    }
                    $usage+=[pscustomobject]@{seconds=[math]::Round(((Get-Date)-$sessionStart).TotalSeconds,2);gpu=[math]::Round($gpuLoad,2);cpu=$cpu;ram=[math]::Round($ram,1);privateMiB=[math]::Round(($procs|Measure-Object PrivatePageCount -Sum).Sum/1MB,2)}
                }
                $gpuIds=@($procs | Where-Object {$_.CommandLine -like "*--type=gpu-process*"} | Select-Object -ExpandProperty ProcessId)
                if ($gpuIds) {
                    $sum=0
                    foreach($s in (Get-Counter '\GPU Process Memory(*)\Dedicated Usage' -ErrorAction SilentlyContinue).CounterSamples){
                        if ($s.InstanceName -match '^pid_(\d+)_' -and $gpuIds -contains [int]$Matches[1]){$sum+=$s.CookedValue}
                    }
                    if($sum -gt 0){$samples+=$sum; if($usage.Count){$usage[-1] | Add-Member -Force -NotePropertyName vramMiB -NotePropertyValue ([math]::Round($sum/1MB,2))}}
                }
                if($Report -and $procs.Count){
                    $usage[-1] | Select-Object *,@{Name='width';Expression={$width}} | ConvertTo-Json -Compress | Add-Content ($Report+'.jsonl') -Encoding utf8
                }
                if($Seconds -gt 600){Start-Sleep -Seconds 8}else{Start-Sleep -Milliseconds 150}
            }
            if($encode -and (!$encode.WaitForExit(30000) -or $encode.ExitCode -ne 0)){throw "Concurrent transcode failed"}
            $row=Get-Content (Join-Path $dir "$width.json") -Raw | ConvertFrom-Json
            if($row.error){throw $row.error}
            if(!$samples.Count -or $row.gpu -match 'unknown|SwiftShader|Basic Render|llvmpipe'){throw "Hardware GPU or dedicated memory samples unavailable"}
            $row | Add-Member -NotePropertyName PeakDedicatedMiB -NotePropertyValue ([math]::Round(($samples|Measure-Object -Maximum).Maximum/1MB,2))
            $row | Add-Member -NotePropertyName usage -NotePropertyValue $usage
            $row | Add-Member -NotePropertyName SampleCount -NotePropertyValue $samples.Count
            $row
        } finally {
            foreach($owned in @($encode,$p)){
                if($owned -and !$owned.HasExited){$owned.Kill(); $owned.WaitForExit()}
            }
        }
    }
    $results | ConvertTo-Json -Depth 5 | Set-Content (Join-Path $dir 'results.json') -Encoding utf8
    if($Report){$results | ConvertTo-Json -Depth 5 | Set-Content $Report -Encoding utf8}
    $results | Format-List
} finally {
    $env:DZX_PREVIEW_SECONDS=$previousSeconds
    Pop-Location
}
