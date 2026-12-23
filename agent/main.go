package main
import("encoding/json";"fmt";"os";"path/filepath";"regexp";"strings")
func cleanName(n string) string {
	n = n[strings.LastIndexAny(n, `/\`)+1:] // not filepath.Base: it takes the "12:" of "12:30 notes.txt" for a drive
	n = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, n)
	n = strings.TrimRight(n, ". ") // Windows drops these, and "a." would then be some other file
	if r := []rune(n); len(r) > 180 {
		ext := []rune(filepath.Ext(n))
		if len(ext) > 20 {
			ext = nil
		}
		n = string(r[:180-len(ext)]) + string(ext)
	}
	if n == "" {
		n = "upload.bin"
	}
	if reservedName.MatchString(n) { // NUL.txt is not a file but a hole: what's sent there is gone
		n = "_" + n
	}
	return n
}
func createNew(dir, name string) (*os.File, string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; ; i++ {
		p := filepath.Join(dir, name)
		if i > 0 {
			p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
		if err == nil || !os.IsExist(err) || i >= 999 {
			return f, p, err
		}
	}
}
type entry struct {Name string `json:"name"`; Dir bool `json:"dir"`; Size int64 `json:"size"`; Mod int64 `json:"mod"`}
type FileChannel struct{sent [][]byte}
func (fc *FileChannel) sendJSON(v any){b,_:=json.Marshal(v);fc.sent=append(fc.sent,b)}
func (fc *FileChannel) sendList(out map[string]any, ents []entry) {
	if len(ents) > 20000 {
		ents = ents[:20000]
	}
	from, size := 0, 0
	for i := range ents {
		b, _ := json.Marshal(ents[i])
		if size += len(b) + 1; size > 48<<10 {
			fc.sendJSON(map[string]any{"ls": out["ls"], "parent": out["parent"], "entries": ents[from:i], "more": true})
			from, size = i, len(b)+1
		}
	}
	if ents = ents[from:]; ents == nil {
		ents = []entry{}
	}
	out["entries"] = ents
	fc.sendJSON(out)
}
var reservedName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9]|conin\$|conout\$)(\.|$)`)
type logFile struct {
	path string
	f    *os.File
	n    int64
}
func (l *logFile) open() error {
	if st, err := os.Stat(l.path); err == nil && st.Size() > 5<<20 {
		os.Rename(l.path, l.path+".old")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	l.f, l.n = f, 0
	if st, err := f.Stat(); err == nil {
		l.n = st.Size()
	}
	return nil
}
func (l *logFile) Write(b []byte) (int, error) {
	if l.n > 5<<20 {
		l.f.Close()
		if err := l.open(); err != nil {
			l.n = 0 // try again after another 5 MB
			return len(b), nil
		}
	}
	n, err := l.f.Write(b)
	l.n += int64(n)
	return n, err
}

func ok(c bool,w string,x ...any){ if c {fmt.Println("PASS",w)} else {fmt.Println("FAIL",w,x)} }
func main(){
 for _,t:=range [][2]string{{"NUL","_NUL"},{"nul.txt","_nul.txt"},{"COM1.log","_COM1.log"},{"console.txt","console.txt"},{"a. . ","a"},{"...","upload.bin"},{"..\\..\\x.txt","x.txt"},{"../../x.txt","x.txt"},{"a:b?.txt","a_b_.txt"},{"","upload.bin"},{"C:\\Windows\\a.dll","a.dll"},{"\x01\x02","__"},{"/","_"}} { g:=cleanName(t[0]); ok(g==t[1],"name "+fmt.Sprintf("%q",t[0]),g) }
 long:=cleanName(strings.Repeat("ü",400)+".jpeg"); ok(len([]rune(long))==180&&strings.HasSuffix(long,".jpeg"),"long name",long)
 d,_:=os.MkdirTemp("","x"); for i,w:=range []string{"a.txt","a (1).txt","a (2).txt"} { f,p,e:=createNew(d,"a.txt"); ok(e==nil&&filepath.Base(p)==w,"new "+w,i,p,e); f.Close() }
 _,_,e:=createNew(d+"/nope","a"); ok(e!=nil,"missing folder is an error, not a hang")
 _,_,e=createNew(d,strings.Repeat("x",300)); ok(e!=nil,"impossible name is an error, not a hang",e)
 for _,n:=range []int{0,1,500,3000,25000}{ fc:=&FileChannel{}; var es []entry; for i:=0;i<n;i++{es=append(es,entry{Name:fmt.Sprintf("файл %d %s.txt",i,strings.Repeat("ж",i%90)),Size:5})}
  fc.sendList(map[string]any{"ls":"C:\\","parent":"drives"},es); tot,mx:=0,0; good:=true; for i,b:=range fc.sent{ var m struct{Ls string;More bool;Entries []entry}; json.Unmarshal(b,&m); tot+=len(m.Entries); mx=max(mx,len(b)); if m.More!=(i<len(fc.sent)-1)||m.Ls!="C:\\"||m.Entries==nil{good=false}; for j,e:=range m.Entries{ if !strings.HasPrefix(e.Name,fmt.Sprintf("файл %d ",tot-len(m.Entries)+j)){good=false} } }
  ok(good&&tot==min(n,20000)&&mx<64000,fmt.Sprintf("listing %d in %d parts, biggest %d",n,len(fc.sent),mx),tot) }
 l:=&logFile{path:d+"/a.log"}; l.open(); line:=[]byte(strings.Repeat("y",999)+"\n"); for i:=0;i<13000;i++{l.Write(line)}; a,_:=os.Stat(d+"/a.log"); b,_:=os.Stat(d+"/a.log.old"); ok(a.Size()+b.Size()<11<<20&&a.Size()>0&&b.Size()>5<<20,"log stays small",a.Size(),b.Size())
}
