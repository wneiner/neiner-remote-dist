# A PC that answers the dashboard's commands the way the real app does, for the page tests.
import json,time,threading,base64,math,random,urllib.request as u
B='http://localhost:8790'
def post(p,b):
    r=u.Request(B+p,json.dumps(b).encode(),{'authorization':'Bearer hk','content-type':'application/json'}); return json.load(u.urlopen(r,timeout=30))
PROGS=[('chrome.exe','Google Chrome',31.2,2140,24,0),('OUTLOOK.EXE','Microsoft Outlook',4.1,512,1,0),('MsMpEng.exe','Antimalware Service Executable',2.6,310,1,0),('explorer.exe','Windows Explorer',.8,180,1,0),('svchost.exe','Host Process for Windows Services',.6,890,71,1),('System','System',.4,1,1,1),
 ('HPSupportAssistantUpdaterHelper.exe','HP Support Assistant Automatic Updater Helper Service',.1,95,2,0),('Spotify.exe','Spotify',0,402,5,0)]+[(f'tool{i}.exe',f'Tool {i}',0,20+i,1,i%5==0) for i in range(30)]
class PC:
    def __init__(s,id='a1',name='wtbpc',**info):
        s.id,s.name,s.info=id,name,dict({'version':'0.4.0','user':'sam','monitors':1,'viewers':0,'stats':dict(cpu=12.4,memUsedGB=18.2,memTotalGB=63.9,diskFreeGB=412,diskTotalGB=1862,uptimeH=61.2)},**info)
        s.seen=[]; s.ended=set(); s.slow=0; s.items=[
         dict(k='virus',s='bad',t='Virus protection is turned off',fix='avon'),
         dict(k='disk-C',s='warn',t='Drive C: is getting full',d='11 GB of 118 GB free',fix='cleanup'),
         dict(k='printer',s='warn',t='3 print jobs stuck',d='Clearing them out usually gets the printer going again.',fix='spooler'),
         dict(k='restart',s='warn',t='Windows is waiting for a restart',d='An update finishes when the PC restarts. It last did 3 weeks ago.',fix='reboot'),
         dict(k='updates',s='ok',t='Windows is up to date',d='Last update 6 days ago'),dict(k='firewall',s='ok',t='The firewall is on'),dict(k='crash',s='ok',t='No crashes in the last two weeks'),dict(k='internet',s='ok',t='The internet is good',d='24 ms to the server, Wi-Fi signal 78%')]
        s.stop=False; threading.Thread(target=s.run,daemon=True).start()
    def answer(s,c,a):
        if c=='programs': return True,json.dumps(dict(cpu=round(random.uniform(9,40),1),used=18.2,total=63.9,programs=[dict(exe=e,name=n,cpu=round(max(0,p+random.uniform(-.3,.3)*p),1),mem=m,n=k,**({'sys':True} if y else {})) for e,n,p,m,k,y in PROGS if e not in s.ended]))
        if c=='history':
            end=int(time.time()//60); cpu=[]; mem=[]
            for i in range(1440):
                h=((end-1439+i)/60)%24; off=300<i<640
                cpu.append(255 if off else int(min(100,max(1,14+10*math.sin(i/37)+random.random()*9+(60 if 900<i<925 else 0))))); mem.append(255 if off else int(48+8*math.sin(i/160)))
            return True,json.dumps(dict(end=end*60000,cpu=base64.b64encode(bytes(cpu)).decode(),mem=base64.b64encode(bytes(mem)).decode()))
        if c=='checkup': return True,json.dumps(dict(at=int(time.time()*1000),items=s.items))
        if c=='fix': return (True,{'cleanup':'Freed 7.4 GB. Drive C: now has 18 GB free.','spooler':'Stuck print jobs are gone and printing was restarted. Print it again.'}[a]) if a!='avon' else (False,"error: Windows doesn't allow this from here. Turn it on in Windows Security on their screen")
        if c=='end': s.ended.add(a); return True,f'Ended {a}.'
        if c=='helpicon': s.info['helpIcon']=a=='on'; return True,'Their desktop now has a “Get help from Wade” icon.' if a=='on' else 'The help icon is gone from their desktop.'
        return True,'done'
    def run(s):
        while not s.stop:
            try: r=post('/api/host/poll',dict(id=s.id,name=s.name,info=s.info))
            except Exception: time.sleep(.3); continue
            for c in r['cmds']:
                s.seen.append((c['cmd'],c['arg'])); 
                if s.slow: time.sleep(s.slow)
                ok,out=s.answer(c['cmd'],c['arg']); post('/api/host/cmdresult',dict(id=s.id,cmdId=c['id'],ok=ok,out=out))
