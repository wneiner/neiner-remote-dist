# A test chart that fills the screen of the PC and writes down everything typed and clicked on it.
#   python chart.py <log file>       F2: moving bars on/off   F3: the reaction patch flips on every key
import sys,time,random,tkinter as tk
from PIL import Image,ImageDraw,ImageFont,ImageTk
log=open(sys.argv[1],'w',buffering=1,encoding='utf-8')
r=tk.Tk(); W,H=r.winfo_screenwidth(),r.winfo_screenheight(); r.overrideredirect(True); r.geometry(f'{W}x{H}+0+0'); r.attributes('-topmost',True)
im=Image.new('RGB',(W,H),'white'); d=ImageDraw.Draw(im); random.seed(4)
f=lambda n,s: ImageFont.truetype(n,s)
y=10
for s in (11,12,13,15,18): # small text, black on white and the hard ones: colored text on dark
    d.text((12,y),f'{s}px The quick brown fox jumps over 0123456789 the lazy dog. Il1| O0 rn m',font=f('segoeui.ttf',s),fill='black'); y+=s+8
d.rectangle((0,y,W//2,y+130),fill='#1e1e1e'); yy=y+6
for i,(t,c) in enumerate([('def connect(self, host):','#dcdcaa'),('    return self.line.open(host)  # comment','#6a9955'),('ERROR: something is red on black','#f44747'),('"a string in orange", 0x1F, true','#ce9178'),('blue keywords: if else for while','#569cd6')]): d.text((12,yy),t,font=f('consola.ttf',14),fill=c); yy+=24
for i in range(120): d.line((W//2+20+i*2,y,W//2+20+i*2,y+60),fill='black' if i%2 else 'white') # one-pixel lines
for i in range(30): d.line((W//2+20,y+70+i*2,W//2+260,y+70+i*2),fill='red' if i%2 else 'blue')
y+=140
for x in range(W): d.line((x,y,x,y+40),fill=(x*255//W,)*3)
for x in range(W): d.line((x,y+44,x,y+84),fill=(x*255//W,120,255-x*255//W))
y+=95
for i in range(24): d.rectangle((i*W//24,y,(i+1)*W//24,y+30),fill=(random.randrange(256),random.randrange(256),random.randrange(256)))
im.save('chart.png'); photo=ImageTk.PhotoImage(im); cv=tk.Canvas(r,width=W,height=H,highlightthickness=0,cursor='arrow'); cv.pack(); cv.create_image(0,0,image=photo,anchor='nw')
PX,PY=W-140,H-140; patch=cv.create_rectangle(PX,PY,PX+100,PY+100,fill='black',outline=''); state=[0,False,False]; bars=[cv.create_rectangle(0,0,0,0,fill=c,outline='') for c in ('#d33','#3a3','#33d')]; T0=[0]
def key(e):
    log.write(f'K {ord(e.char) if e.char else 0} {e.keysym}\n')
    if e.keysym=='F2':
        state[1]=not state[1]
        if state[1]: T0[0]=time.time(); move()
        else: [cv.coords(b,0,0,0,0) for b in bars]
        return
    if e.keysym=='F3': state[2]=not state[2]; return
    if state[2]: state[0]^=1; cv.itemconfig(patch,fill='white' if state[0] else 'black'); r.update_idletasks()
n=[0,0]
def move():
    if not state[1]: return
    t=time.time()-T0[0]; n[0]+=1
    if int(t)!=n[1]: log.write(f'R {n[0]}\n'); n[0]=0; n[1]=int(t)
    for i,b in enumerate(bars): x=int((t*(300+i*170))%(W+80))-80; cv.coords(b,x,H-330+i*50,x+80,H-290+i*50)
    r.after(8,move)
r.bind('<Key>',key); r.bind('<Motion>',lambda e: log.write(f'M {e.x_root} {e.y_root}\n')); r.bind('<Button>',lambda e: log.write(f'B {e.num} {e.x_root} {e.y_root}\n')); r.bind('<ButtonRelease>',lambda e: log.write(f'U {e.num} {e.x_root} {e.y_root}\n')); r.bind('<MouseWheel>',lambda e: log.write(f'W {e.delta}\n'))
def front(): r.lift(); r.focus_force(); cv.focus_set()
[r.after(t,front) for t in (300,1500,6000)]; log.write(f'S {W} {H} {PX+50} {PY+50}\n')
if 'move' in sys.argv: state[1]=True; T0[0]=time.time(); r.after(500,move)
r.mainloop()
