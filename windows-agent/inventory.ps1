$ErrorActionPreference = 'Stop'
function Read-Cim($Class) {
    try { @(Get-CimInstance -ClassName $Class -OperationTimeoutSec 2 -ErrorAction Stop) } catch { @() }
}
$system = @(Read-Cim 'Win32_ComputerSystem') | Select-Object -First 1
$bios = @(Read-Cim 'Win32_BIOS') | Select-Object -First 1
$board = @(Read-Cim 'Win32_BaseBoard') | Select-Object -First 1
$cpus = @(Read-Cim 'Win32_Processor')
$os = @(Read-Cim 'Win32_OperatingSystem') | Select-Object -First 1
$memory = @(Read-Cim 'Win32_PhysicalMemory')
$arrays = @(Read-Cim 'Win32_PhysicalMemoryArray')
$video = @(Read-Cim 'Win32_VideoController')
$drives = @(Read-Cim 'Win32_DiskDrive')
$storage = @()
try { $storage = @(Get-PhysicalDisk -ErrorAction Stop) } catch {}
$modules = @($memory | Select-Object -First 64 | ForEach-Object {
    $type = switch ([int]$_.SMBIOSMemoryType) { 20 {'DDR'} 21 {'DDR2'} 24 {'DDR3'} 26 {'DDR4'} 27 {'LPDDR'} 28 {'LPDDR2'} 29 {'LPDDR3'} 30 {'LPDDR4'} 34 {'DDR5'} 35 {'LPDDR5'} default {'Unknown'} }
    [pscustomobject]@{Slot=[string]$_.DeviceLocator;Bank=[string]$_.BankLabel;Capacity=[uint64]$_.Capacity;
        Speed=[uint32]$_.Speed;configured_speed=[uint32]$_.ConfiguredClockSpeed;Type=$type;
        Manufacturer=[string]$_.Manufacturer;part_number=([string]$_.PartNumber).Trim();Serial=([string]$_.SerialNumber).Trim()}
})
$processors = @($cpus | Select-Object -First 16 | ForEach-Object {
    [pscustomobject]@{Name=[string]$_.Name;Socket=[string]$_.SocketDesignation;Cores=[uint32]$_.NumberOfCores;
        Threads=[uint32]$_.NumberOfLogicalProcessors;max_mhz=[uint32]$_.MaxClockSpeed;l2_kb=[uint32]$_.L2CacheSize;
        l3_kb=[uint32]$_.L3CacheSize;virtualization_enabled=$_.VirtualizationFirmwareEnabled}
})
$physical = @($drives | Select-Object -First 64 | ForEach-Object {
    $disk = $_
    $extra = @($storage | Where-Object { [string]$_.DeviceId -eq [string]$disk.Index }) | Select-Object -First 1
    [pscustomobject]@{Index=[uint32]$disk.Index;Model=([string]$disk.Model).Trim();Serial=([string]$disk.SerialNumber).Trim();
        Capacity=[uint64]$disk.Size;Firmware=[string]$disk.FirmwareRevision;Interface=[string]$disk.InterfaceType;
        media_type=[string]$extra.MediaType;bus_type=[string]$extra.BusType;Health=[string]$extra.HealthStatus;
        Status=[string]$disk.Status;Partitions=[uint32]$disk.Partitions}
})
$graphics = @($video | Select-Object -First 16 | ForEach-Object {
    [pscustomobject]@{Name=[string]$_.Name;Driver=[string]$_.DriverVersion;Width=[uint32]$_.CurrentHorizontalResolution;
        Height=[uint32]$_.CurrentVerticalResolution;refresh_hz=[uint32]$_.CurrentRefreshRate}
})
[pscustomobject]@{
    Manufacturer=[string]$system.Manufacturer;Model=[string]$system.Model;Serial=[string]$bios.SerialNumber;
    CPUModel=($cpus.Name -join ', ');Cores=[uint32](($cpus | Measure-Object NumberOfCores -Sum).Sum);
    CPUMHz=if($cpus.Count){$cpus[0].MaxClockSpeed}else{0};
    GPUs=@($video | ForEach-Object {$_.Name});OS=([string]$os.Caption+' '+[string]$os.Version).Trim();
    BoardManufacturer=[string]$board.Manufacturer;BoardModel=[string]$board.Product;
    BIOSVersion=[string]$bios.SMBIOSBIOSVersion;LoggedUser=[string]$system.UserName;Domain=[string]$system.Domain;
    MemorySlots=[uint32](($arrays | Measure-Object MemoryDevices -Sum).Sum);
    MemoryModules=$modules;Processors=$processors;PhysicalDisks=$physical;Graphics=$graphics
} | ConvertTo-Json -Depth 6 -Compress
