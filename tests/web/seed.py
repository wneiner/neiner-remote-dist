import json,time,urllib.request as u
def call(p,b,t='hk'):
    r=u.Request('http://localhost:8790'+p,json.dumps(b).encode() if b is not None else None,{'authorization':'Bearer '+t,'content-type':'application/json'}); return json.load(u.urlopen(r))
def sql(s): return json.load(u.urlopen(u.Request('http://localhost:8790/_sql',s.encode())))
def seed():
    H=[('a1','wtbpc','sam','0.3.15',0,dict(cpu=12.4,memUsedGB=18.2,memTotalGB=63.9,diskFreeGB=412,diskTotalGB=1862,uptimeH=61.2)),('b2','Office PC','','0.3.15',0,dict(cpu=71,memUsedGB=7.1,memTotalGB=8,diskFreeGB=9,diskTotalGB=127,uptimeH=402)),('c3','Parents Laptop','TV','0.3.4',0,None),('d4','Test VM','alex','0.3.15',1,dict(cpu=36.9,memUsedGB=25.6,memTotalGB=31.6,diskFreeGB=52,diskTotalGB=237,uptimeH=267))]
    try: call('/api/login',{'password':'pw'})
    except Exception: pass
    now=int(time.time()*1000)
    for i,n,usr,v,w,s in H:
        inf={'monitors':1,'user':usr,'version':v,'viewers':w}
        if s: inf['stats']=s; inf['input']='on Default'
        sql("INSERT INTO hosts (id,name,info,last_seen,ip) VALUES ('%s','%s','%s',%d,'1.1.1.1') ON CONFLICT(id) DO UPDATE SET info=excluded.info,last_seen=excluded.last_seen RETURNING id"%(i,n,json.dumps(inf),now+600000))
    sql("INSERT INTO hosts (id,name,info,last_seen,ip) VALUES ('e5','Garage PC','{\"version\":\"0.3.14\",\"user\":\"\"}',%d,'2') ON CONFLICT(id) DO NOTHING RETURNING id"%(now-7200000))
if __name__=='__main__': seed()
