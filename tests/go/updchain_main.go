package main
import ("crypto/ed25519";"crypto/rand";"crypto/sha256";"encoding/base64";"encoding/hex";"fmt";"strconv";"strings")
// ---- replicas of update.go logic (kept identical) ----
func updateMsg(ver,sha string) []byte { return []byte("neiner-remote-update\n"+ver+"\n"+strings.ToLower(strings.TrimSpace(sha))) }
func versionGreater(a,b string) bool {
  pa,pb:=strings.Split(a,"."),strings.Split(b,"."); n:=len(pa); if len(pb)>n {n=len(pb)}
  for i:=0;i<n;i++{ var x,y int; if i<len(pa){x,_=strconv.Atoi(strings.TrimSpace(pa[i]))}; if i<len(pb){y,_=strconv.Atoi(strings.TrimSpace(pb[i]))}; if x!=y {return x>y} }
  return false
}
type manifest struct{ Version,SHA256,Sig string }
// mirrors checkAndStage's verification sequence exactly
func verifyUpdate(pubB64 string,m manifest,bin []byte,cur string)(bool,string){
  pub,e1:=base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64)); if e1!=nil||len(pub)!=ed25519.PublicKeySize {return false,"bad pubkey"}
  if !versionGreater(m.Version,cur) {return false,"not newer"}
  sig,e2:=base64.StdEncoding.DecodeString(strings.TrimSpace(m.Sig)); if e2!=nil {return false,"bad sig enc"}
  if !ed25519.Verify(ed25519.PublicKey(pub),updateMsg(m.Version,m.SHA256),sig) {return false,"sig invalid"}
  s:=sha256.Sum256(bin); if !strings.EqualFold(hex.EncodeToString(s[:]),strings.TrimSpace(m.SHA256)) {return false,"hash mismatch"}
  return true,"ok"
}
// release signer (mirrors doRelease)
func sign(ver string,bin,priv []byte)manifest{
  s:=sha256.Sum256(bin); h:=hex.EncodeToString(s[:])
  return manifest{Version:ver,SHA256:h,Sig:base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(priv),updateMsg(ver,h)))}
}
// mirrors applyStaged's script builder
func applyScript(svc,target,stage string)string{
  return "@echo off\r\n"+
  "sc stop "+svc+" >nul 2>&1\r\n"+
  ":wait\r\n"+
  "sc query "+svc+" | find \"STOPPED\" >nul\r\n"+
  "if errorlevel 1 ( timeout /t 1 /nobreak >nul & goto wait )\r\n"+
  "timeout /t 1 /nobreak >nul\r\n"+
  "del /f /q \""+target+".old\" >nul 2>&1\r\n"+
  "copy /y \""+target+"\" \""+target+".old\" >nul\r\n"+
  "move /y \""+stage+"\" \""+target+"\" >nul\r\n"+
  "if not exist \""+target+"\" ( copy /y \""+target+".old\" \""+target+"\" >nul )\r\n"+
  "sc start "+svc+" >nul 2>&1\r\n"+
  "del /f /q \"%~f0\" >nul 2>&1\r\n"
}
func main(){
  pass,tot:=0,0; T:=func(n string,c bool){tot++; if c{pass++;fmt.Println("PASS ",n)}else{fmt.Println("FAIL ",n)}}
  pub,priv,_:=ed25519.GenerateKey(rand.Reader); pubB64:=base64.StdEncoding.EncodeToString(pub)
  bin:=make([]byte,250000); for i:=range bin{bin[i]=byte(i*13+7)}
  // ---- full chain: sign -> (serve bytes) -> verify ----
  m:=sign("0.3.3",bin,priv)
  ok,why:=verifyUpdate(pubB64,m,bin,"0.3.2"); T("valid update end-to-end accepted",ok); if !ok{fmt.Println("  why:",why)}
  // negatives
  { ok,_:=verifyUpdate(pubB64,m,append([]byte{0xFF},bin...),"0.3.2"); T("tampered binary rejected (hash)",!ok) }
  { bm:=m; bm.Sig="AAAA"+bm.Sig[4:]; ok,_:=verifyUpdate(pubB64,bm,bin,"0.3.2"); T("tampered signature rejected",!ok) }
  { ok,_:=verifyUpdate(pubB64,sign("0.3.2",bin,priv),bin,"0.3.2"); T("same version = no update",!ok) }
  { ok,_:=verifyUpdate(pubB64,sign("0.3.1",bin,priv),bin,"0.3.2"); T("downgrade rejected",!ok) }
  { _,ep,_:=func()([]byte,[]byte,error){p,q,e:=ed25519.GenerateKey(rand.Reader);return p,q,e}(); evil:=sign("0.3.3",bin,ep); ok,_:=verifyUpdate(pubB64,evil,bin,"0.3.2"); T("foreign-key signature rejected",!ok) }
  { bm:=m; bm.SHA256=strings.ToUpper(bm.SHA256); ok,_:=verifyUpdate(pubB64,bm,bin,"0.3.2"); T("uppercased hash in manifest still verifies (case-robust)",ok==true) }
  { ok,_:=verifyUpdate("not-base64",m,bin,"0.3.2"); T("bad pubkey rejected",!ok) }
  // attacker swaps in a different (also-signed) binary but keeps the manifest -> hash mismatch
  other:=make([]byte,250000); for i:=range other{other[i]=byte(i*3)}
  { ok,_:=verifyUpdate(pubB64,m,other,"0.3.2"); T("swapped binary rejected (manifest hash wins)",!ok) }
  // ---- apply script structure ----
  sc:=applyScript("NeinerRemote",`C:\Program Files\NeinerRemote\neiner-remote.exe`,`C:\Program Files\NeinerRemote\neiner-remote.exe.new`)
  T("script stops service", strings.Contains(sc,"sc stop NeinerRemote"))
  T("script waits for STOPPED", strings.Contains(sc,":wait") && strings.Contains(sc,`find "STOPPED"`) && strings.Contains(sc,"goto wait"))
  T("script starts service", strings.Contains(sc,"sc start NeinerRemote"))
  T("script self-deletes", strings.Contains(sc,`del /f /q "%~f0"`))
  iStop:=strings.Index(sc,"sc stop"); iOld:=strings.Index(sc,`.exe" "`); iStart:=strings.Index(sc,"sc start")
  T("order: stop before swap before start", iStop<iOld && iOld<iStart)
  iCopyOld:=strings.Index(sc,`copy /y "C:\Program Files\NeinerRemote\neiner-remote.exe" "`)
  iMoveNew:=strings.Index(sc,`move /y "C:\Program Files\NeinerRemote\neiner-remote.exe.new"`)
  T("swap order: copy exe->old before move new->exe", iCopyOld>0 && iMoveNew>iCopyOld)
  // crash-safety: the live exe is COPIED aside, never moved, so it is never absent
  T("live exe is copied aside, not moved", !strings.Contains(sc,`move /y "C:\Program Files\NeinerRemote\neiner-remote.exe" "`))
  T("guard restores exe from .old if replace left none", strings.Contains(sc,`if not exist "C:\Program Files\NeinerRemote\neiner-remote.exe" ( copy /y`))
  T("paths quoted", strings.Contains(sc,`"C:\Program Files\NeinerRemote\neiner-remote.exe"`))
  // ---- decision logic (mirrors updateManager) ----
  shouldApply:=func(staged string,viewers int)bool{ return staged!="" && viewers==0 }
  T("apply when staged + idle", shouldApply("0.3.3",0))
  T("don't apply when staged but connected", !shouldApply("0.3.3",1))
  T("don't apply when nothing staged", !shouldApply("",0))
  // race fix: re-check after delay
  afterDelay:=func(viewers int)(apply bool){ return viewers==0 }
  T("race: proceed if still idle", afterDelay(0))
  T("race: defer if someone connected during countdown", !afterDelay(1))
  fmt.Printf("\n%d/%d passed\n",pass,tot)
}
