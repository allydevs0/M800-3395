import { useState, useEffect, useRef } from 'react';
import './index.css';
import { SetColor, SetBrightness, StartMusicSync, StopMusicSync, SetDPI, StartScreenSync, StopScreenSync, SetEffect, SaveProfile, LoadProfile, ListProfiles, ApplyProfile, SetButtonMapping, GetConnectionInfo, ForceRescan, GetMemoryUsage, GetRawDevicePaths, ExportDiagnostics, GetDiscoveryLogs, UpdateMusicSyncColor } from '../wailsjs/go/main/App';
import { main } from '../wailsjs/go/models';
import mouseImg from './assets/mouse.png';

function App() {
  const [activeTab, setActiveTab] = useState<'static' | 'sync' | 'dpi' | 'screen' | 'btns' | 'settings'>('static');
  const [color, setColor] = useState('#44d62c'); // Default Razer Green
  const [brightnessUI, setBrightnessUI] = useState(100);
  const [syncActive, setSyncActive] = useState(false);
  const [syncMode, setSyncMode] = useState(1); // 1: Static, 2: Random, 3: Heatmap
  const [sensitivity, setSensitivity] = useState(0.3);
  const [status, setStatus] = useState('DEVICE READY');

  const [dpiStages, setDpiStages] = useState<main.DPIStage[]>([
    main.DPIStage.createFrom({ value: 800, color: '#ff0000' }),
    main.DPIStage.createFrom({ value: 1600, color: '#44d62c' }),
    main.DPIStage.createFrom({ value: 3200, color: '#0000ff' }),
    main.DPIStage.createFrom({ value: 6400, color: '#ffff00' })
  ]);
  const [activeDpiStage, setActiveDpiStage] = useState(1);
  
  const [lightMode, setLightMode] = useState(0x10);
  const [lightSpeed, setLightSpeed] = useState(0x01);
  const [profiles, setProfiles] = useState<string[]>([]);
  const [currentProfileName, setCurrentProfileName] = useState('Default');

  const [buttonMap, setButtonMap] = useState<number[]>([1, 2, 3, 4, 13, 1]); // ID matching Report 08 fragments
  const [connectionMode, setConnectionMode] = useState('Scanning...');
  const [ramUsage, setRamUsage] = useState(0);
  const [rawPaths, setRawPaths] = useState<string[]>([]);
  const [showDiag, setShowDiag] = useState(false);
  const [discoveryLogs, setDiscoveryLogs] = useState<string[]>([]);



  const brightnessTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    refreshProfiles();
    checkHardware();
    
    // Telemetry loop for memory monitoring (lowered frequency to save RAM)
    const timer = setInterval(async () => {
      const mem = await GetMemoryUsage();
      setRamUsage(mem);
    }, 10000);

    return () => {
      StopMusicSync();
      StopScreenSync();
      clearInterval(timer);
      if (brightnessTimeoutRef.current) clearTimeout(brightnessTimeoutRef.current);
    };
  }, []);

  const checkHardware = async () => {
    const info = await GetConnectionInfo();
    setConnectionMode(info);
  };

  const handleRescan = async () => {
    setConnectionMode('Scanning...');
    const result = await ForceRescan();
    setConnectionMode(result);
    // Fetch logs after rescan session
    const logs = await GetDiscoveryLogs();
    setDiscoveryLogs(logs);
  };

  const handleShowDiag = async () => {
    try {
      const paths = await GetRawDevicePaths();
      setRawPaths(paths || []);
      setShowDiag(true);
    } catch (e) { setStatus('DIAG FAIL'); }
  };

  const handleCopyDiag = () => {
    navigator.clipboard.writeText(rawPaths.join('\n'));
    setStatus('COPIED');
  };

  const handleExportDiag = async () => {
    const msg = await ExportDiagnostics();
    setStatus(msg.toUpperCase());
  };

  const refreshProfiles = async () => {
    try {
      const list = await ListProfiles();
      setProfiles(list || []);
    } catch(e) { /* silent */ }
  };

  const handleApplyProfile = async (name: string) => {
    try {
      const data = await LoadProfile(name);
      await ApplyProfile(data);
      setLightMode(data.lightMode);
      setLightSpeed(data.lightSpeed);
      setDpiStages(data.dpiStages);
      setActiveDpiStage(data.activeDpi);
      setColor(data.color);
      setButtonMap(data.buttons || [1, 2, 3, 4, 13, 1]);
      setCurrentProfileName(name);
      setStatus(`PROFILE: ${name.toUpperCase()}`);
    } catch (err) { setStatus(`ERROR: ${err}`); }
  };


  const handleSaveProfile = async () => {
    const data = main.ProfileData.createFrom({
      name: currentProfileName,
      dpiStages: dpiStages,
      activeDpi: activeDpiStage,
      lightMode: lightMode,
      lightSpeed: lightSpeed,
      color: color,
      buttons: buttonMap
    });
    await SaveProfile(data);
    refreshProfiles();
    setStatus('SAVED');
  };


  const changeDPI = async (idx: number, stage: main.DPIStage) => {
    setActiveDpiStage(idx);
    await SetDPI(idx, 0x3f, dpiStages);
    setStatus(`DPI: ${stage.value}`);
  };

  const handleModeChange = (mode: any) => {
    setActiveTab(mode);
    StopMusicSync();
    StopScreenSync();
    setSyncActive(false);
  };

  return (
    <div className="app-container">
      {/* Razer Top Navigation */}
      <header className="header-nav">
        <div style={{ color: '#44d62c', fontWeight: 800, fontSize: '18px', marginRight: '20px' }}>M800</div>
        <div className={`nav-item ${activeTab === 'dpi' ? 'active' : ''}`} onClick={() => handleModeChange('dpi')}>Performance</div>
        <div className={`nav-item ${activeTab === 'static' ? 'active' : ''}`} onClick={() => handleModeChange('static')}>Lighting</div>
        <div className={`nav-item ${activeTab === 'sync' ? 'active' : ''}`} onClick={() => handleModeChange('sync')}>Audio</div>
        <div className={`nav-item ${activeTab === 'screen' ? 'active' : ''}`} onClick={() => handleModeChange('screen')}>Visualizer</div>
        <div className={`nav-item ${activeTab === 'btns' ? 'active' : ''}`} onClick={() => handleModeChange('btns')}>Customize</div>
        <div className={`nav-item ${activeTab === 'settings' ? 'active' : ''}`} onClick={() => handleModeChange('settings')}>Settings</div>
      </header>

      <main className="main-content">
        {/* Device Central Viewport */}
        <section className="viewport">
          <img src={mouseImg} alt="M800" className="mouse-img" />
        </section>

        {/* Dynamic Config Sidebar (Right Side) */}
        <aside className="config-side animate-fade">
          
          {activeTab === 'settings' && (
            <div className="flex-col">
              <div className="config-card">
                <div className="card-title">Hardware Scanner</div>
                <div className="flex-col" style={{ gap: '16px' }}>
                  <div className="flex-row" style={{ background: '#000', padding: '12px', borderRadius: '4px', border: '1px solid #222' }}>
                    <div style={{ 
                      width: '12px', height: '12px', borderRadius: '50%', 
                      background: connectionMode.includes('No') ? '#ff4040' : '#44d62c',
                      boxShadow: connectionMode.includes('No') ? 'none' : '0 0 10px rgba(68,214,44,0.5)'
                    }}></div>
                    <span style={{ flex: 1, fontSize: '14px', fontWeight: 600 }}>{connectionMode}</span>
                  </div>
                  <div style={{ fontSize: '10px', color: 'var(--text-muted)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', border: '1px solid #111', padding: '4px' }}>
                    PATH: {connectionMode.includes('No') ? 'N/A' : 'Col04 Detected'}
                  </div>
                  <button className="btn active" onClick={handleRescan} style={{ width: '100%' }}>RE-SCAN DEVICE</button>
                  <button className="btn" onClick={handleShowDiag} style={{ width: '100%', marginTop: '4px', opacity: 0.6, fontSize: '10px' }}>OPEN HARDWARE DIAGNOSTICS</button>

                  {showDiag && (
                    <div className="animate-fade" style={{ background: '#080808', border: '1px solid #222', padding: '8px', maxHeight: '150px', overflowY: 'auto', fontSize: '10px', fontFamily: 'monospace', color: '#888' }}>
                      <div className="flex-row" style={{ justifyContent: 'space-between', marginBottom: '8px' }}>
                        <span style={{ color: 'var(--razer-green)', fontWeight: 800 }}>RAW HID BUS SCAN:</span>
                        <div className="flex-row" style={{ gap: '8px' }}>
                           <span onClick={handleCopyDiag} style={{ cursor: 'pointer', textDecoration: 'underline', color: '#fff' }}>COPY</span>
                           <span onClick={handleExportDiag} style={{ cursor: 'pointer', textDecoration: 'underline', color: '#fff' }}>EXPORT</span>
                        </div>
                      </div>
                      {rawPaths.length === 0 ? 'No HID items found' : rawPaths.map((p, i) => (
                        <div key={i} style={{ marginBottom: '4px', borderBottom: '1px solid #111', paddingBottom: '2px', wordBreak: 'break-all' }}>
                          {p.toLowerCase().includes('1d57') || p.toLowerCase().includes('258a') ? <span style={{ color: '#fff' }}>▶ {p}</span> : p}
                        </div>
                      ))}

                      <div style={{ marginTop: '15px', marginBottom: '8px', color: '#ffaa00', fontWeight: 800 }}>DISCOVERY SESSION LOGS (DEBUG):</div>
                      <div style={{ padding: '4px', background: '#111', color: '#ccc', fontStyle: 'italic' }}>
                        {discoveryLogs.length === 0 ? 'Click RE-SCAN to generate logs' : discoveryLogs.map((l, i) => (
                          <div key={i} style={{ marginBottom: '2px', borderBottom: '1px solid #222' }}>{l}</div>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              </div>

              <div className="config-card">
                <div className="card-title">System Health</div>
                <div className="flex-col" style={{ gap: '4px' }}>
                  <div className="flex-row" style={{ justifyContent: 'space-between' }}>
                    <span style={{ fontSize: '12px', color: 'var(--text-muted)' }}>RAM FOOTPRINT</span>
                    <span style={{ color: ramUsage > 35 ? '#ffaa00' : '#44d62c', fontWeight: 800 }}>{ramUsage.toFixed(1)} MB</span>
                  </div>
                  <div style={{ width: '100%', height: '4px', background: '#333', borderRadius: '2px', overflow: 'hidden' }}>
                    <div style={{ width: `${(ramUsage/40)*100}%`, height: '100%', background: 'var(--razer-green)' }}></div>
                  </div>
                  <span style={{ fontSize: '10px', color: 'var(--text-muted)', marginTop: '4px' }}>TARGET: &lt; 40.0 MB</span>
                </div>
              </div>
            </div>
          )}

          {activeTab === 'btns' && (
            <div className="flex-col">
              <div className="config-card">
                <div className="card-title">Button Customization</div>
                <div className="flex-col" style={{ gap: '12px' }}>
                  {['Button 1 (Left)', 'Button 2 (Right)', 'Button 3 (Middle)', 'Button 4 (Forward)', 'Button 5 (Backward)', 'Button 6 (DPI)'].map((label, idx) => (
                    <div key={idx} className="flex-col" style={{ gap: '4px' }}>
                      <span style={{ fontSize: '11px', color: 'var(--text-muted)' }}>{label}</span>
                      <select 
                        value={buttonMap[idx]} 
                        onChange={(e) => {
                          const newMap = [...buttonMap];
                          newMap[idx] = parseInt(e.target.value);
                          setButtonMap(newMap);
                          SetButtonMapping(newMap);
                          setStatus(`REMAPPED ${label.toUpperCase()}`);
                        }}
                        style={{ width: '100%', background: '#000', border: '1px solid #333', color: '#fff', fontSize: '12px', padding: '6px' }}
                      >
                        <option value={1}>Left Click</option>
                        <option value={2}>Right Click</option>
                        <option value={3}>Middle Button</option>
                        <option value={4}>Forward</option>
                        <option value={13}>Backward</option>
                        <option value={6}>Double Click</option>
                        <option value={7}>Fire Button</option>
                        <option value={8}>Easy Aim</option>
                        <option value={11}>Scroll Up</option>
                        <option value={12}>Scroll Down</option>
                        <option value={255}>Disabled</option>
                      </select>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}

          {activeTab === 'static' && (
            <div className="flex-col">
              <div className="config-card">
                <div className="card-title">Quick Effects</div>
                <div className="flex-row" style={{ flexWrap: 'wrap', gap: '8px' }}>
                  {[0x10, 0x40, 0x70, 0xb0].map(m => (
                    <button 
                      key={m}
                      className={`btn ${lightMode === m ? 'active' : ''}`}
                      onClick={() => {
                        setLightMode(m);
                        const r = parseInt(color.slice(1, 3), 16);
                        const g = parseInt(color.slice(3, 5), 16);
                        const b = parseInt(color.slice(5, 7), 16);
                        SetEffect(m, lightSpeed, r, g, b);
                      }}
                    >
                      {m === 0x10 ? 'Static' : m === 0x40 ? 'Breathing' : m === 0x70 ? 'Spectrum' : 'Wave'}
                    </button>
                  ))}
                </div>
              </div>

              <div className="config-card">
                <div className="card-title">Color Selection</div>
                <input type="color" value={color} onChange={(e) => {
                    setColor(e.target.value);
                    const r = parseInt(e.target.value.slice(1, 3), 16);
                    const g = parseInt(e.target.value.slice(3, 5), 16);
                    const b = parseInt(e.target.value.slice(5, 7), 16);
                    SetColor(r, g, b);
                }} style={{ width: '100%', height: '40px', background: 'none', border: '1px solid #333', cursor: 'pointer' }} />
              </div>

              <div className="config-card">
                <div className="card-title">Brightness <span>{brightnessUI}%</span></div>
                <input type="range" min="1" max="100" value={brightnessUI} onChange={(e) => {
                  const val = parseInt(e.target.value);
                  setBrightnessUI(val);
                  if (brightnessTimeoutRef.current) clearTimeout(brightnessTimeoutRef.current);
                  brightnessTimeoutRef.current = setTimeout(() => {
                    const scaled = Math.round(1 + ((val - 1) / 99) * 7);
                    const levelByte = 160 + scaled; 
                    const r = parseInt(color.slice(1, 3), 16);
                    const g = parseInt(color.slice(3, 5), 16);
                    const b = parseInt(color.slice(5, 7), 16);
                    SetBrightness(levelByte, r, g, b);
                  }, 60);
                }} />
              </div>
            </div>
          )}

          {activeTab === 'dpi' && (
            <div className="flex-col">
              <div className="config-card">
                <div className="card-title">Sensitivity Stages</div>
                <div className="flex-col">
                  {dpiStages.map((s, i) => (
                    <div key={i} className="flex-row" style={{ background: activeDpiStage === i ? '#222' : 'none', padding: '10px', borderRadius: '4px' }}>
                      <div style={{ width: '10px', height: '10px', borderRadius: '50%', background: s.color }}></div>
                      <span style={{ flex: 1, fontSize: '13px' }}>Stage {i+1}</span>
                      <input 
                        type="number" value={s.value} 
                        onChange={(e) => {
                          const newStages = [...dpiStages];
                          newStages[i].value = parseInt(e.target.value);
                          setDpiStages(newStages);
                        }}
                        style={{ width: '60px', background: '#000', border: '1px solid #333', color: '#fff', fontSize: '12px' }}
                      />
                      <button className={`btn ${activeDpiStage === i ? 'active' : ''}`} onClick={() => changeDPI(i, s)}>SET</button>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}

          {activeTab === 'sync' && (
            <div className="flex-col">
              <div className="config-card">
                <div className="card-title">Audio Reactive</div>
                <button 
                  className={`btn ${syncActive ? 'active' : ''}`} 
                  style={{ width: '100%' }}
                  onClick={async () => {
                    if (syncActive) {
                      await StopMusicSync();
                      setSyncActive(false);
                    } else {
                      const r = parseInt(color.slice(1, 3), 16);
                      const g = parseInt(color.slice(3, 5), 16);
                      const b = parseInt(color.slice(5, 7), 16);
                      await StartMusicSync(sensitivity, syncMode, r, g, b);
                      setSyncActive(true);
                    }
                  }}
                  >
                    {syncActive ? 'STOP SYNC' : 'START SYNC'}
                  </button>

                  <div className="flex-row" style={{ marginTop: '12px', gap: '4px' }}>
                    {[
                      { id: 1, name: 'Static' },
                      { id: 2, name: 'Random' },
                      { id: 3, name: 'Heatmap' }
                    ].map(m => (
                      <button 
                        key={m.id}
                        className={`btn ${syncMode === m.id ? 'active' : ''}`}
                        style={{ flex: 1, fontSize: '10px', height: '30px' }}
                        onClick={() => setSyncMode(m.id)}
                      >
                        {m.name.toUpperCase()}
                      </button>
                    ))}
                  </div>

                  {syncMode === 1 && (
                    <div className="flex-col" style={{ marginTop: '12px' }}>
                      <div className="card-title" style={{ fontSize: '11px', color: 'var(--text-muted)' }}>Sync Color</div>
                      <input type="color" value={color} onChange={(e) => {
                          const newColor = e.target.value;
                          setColor(newColor);
                          if (syncActive) {
                              const r = parseInt(newColor.slice(1, 3), 16);
                              const g = parseInt(newColor.slice(3, 5), 16);
                              const b = parseInt(newColor.slice(5, 7), 16);
                              UpdateMusicSyncColor(r, g, b);
                          }
                      }} style={{ width: '100%', height: '30px', background: 'none', border: '1px solid #333', cursor: 'pointer' }} />
                    </div>
                  )}

              </div>
            </div>
          )}

          {activeTab === 'screen' && (
            <div className="flex-col">
              <div className="config-card">
                <div className="card-title">Screen Mirror</div>
                <button 
                  className={`btn ${syncActive ? 'active' : ''}`} 
                  style={{ width: '100%' }}
                  onClick={async () => {
                    if (syncActive) {
                      await StopScreenSync();
                      setSyncActive(false);
                    } else {
                      await StartScreenSync();
                      setSyncActive(true);
                    }
                  }}
                >
                  {syncActive ? 'STOP AMBILIGHT' : 'START AMBILIGHT'}
                </button>
              </div>
            </div>
          )}

          {/* Profile Persistence Area */}
          <div className="config-card" style={{ marginTop: 'auto' }}>
            <div className="card-title">Profiles</div>
            <select style={{ width: '100%', marginBottom: '10px' }} onChange={(e) => handleApplyProfile(e.target.value)}>
              {profiles.map(p => <option key={p} value={p}>{p}</option>)}
            </select>
            <div className="flex-row">
              <input 
                type="text" value={currentProfileName} 
                onChange={(e) => setCurrentProfileName(e.target.value)}
                style={{ flex: 1, background: '#000', border: '1px solid #333', color: '#fff', padding: '4px' }}
              />
              <button className="btn" onClick={handleSaveProfile}>SAVE</button>
            </div>
          </div>
        </aside>
      </main>

      <footer className="status-bar">
        <span>{status}</span>
        <span>M800 3395 BEKEN BK3633 SDK v1.2</span>
      </footer>
    </div>
  );
}

export default App;
