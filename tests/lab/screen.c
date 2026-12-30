#include "screen.h"
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <time.h>
// A made-up screen: text that scrolls (/tmp/lab_mode is 1 or not there), nothing (0), a line being typed (2). Size: LABW, LABH.
static int W=1024,H=768; static uint8_t *px; static unsigned n; static unsigned char glyph[96][16];
const char *nr_error(void){return "";} const char *nr_how(void){return "lab";}
int nr_monitors(nr_mon*o,int max){o[0].w=W;o[0].h=H;strcpy(o[0].name,"lab");return 1;}
int nr_open(int k){ if(getenv("LABW")){W=atoi(getenv("LABW"));H=atoi(getenv("LABH"));} if(!px){px=malloc(W*H*4); srand(5); for(int i=1;i<96;i++)for(int y=3;y<14;y++)glyph[i][y]=rand()&rand()|(1<<(rand()%7));} return 0;}
void nr_close(void){}
static int mode(void){ FILE*f=fopen("/tmp/lab_mode","r"); int m=1; if(f){ if(fscanf(f,"%d",&m)!=1)m=1; fclose(f);} return m; }
static unsigned h(unsigned a){a^=a>>16;a*=0x45d9f3b;a^=a>>16;a*=0x45d9f3b;return a^a>>16;}
int nr_grab(nr_info*in){ static double t0; static int m=-1; struct timespec t; clock_gettime(CLOCK_MONOTONIC,&t); double now=t.tv_sec+t.tv_nsec/1e9; if(!t0)t0=now;
 static unsigned lastm; if(n%16==0){m=mode();} n++; in->w=W;in->h=H;in->curW=0; if(m==0&&n>1)return 0; if(m==2&&n%4&&n>1)return 0; (void)lastm;
 int off=m==1?n*4:0; for(int y=0;y<H;y++){int yy=y+off,row=yy/16,g=yy%16; uint32_t*p=(uint32_t*)(px+(size_t)y*W*4); for(int c=0;c<W/8;c++){ unsigned r=h(row*733+c); int k=(c%(20+row%50)>14+row%9)?0:1+r%95; if(m==2&&y/16==20)k=c<(int)(n/4%100)?1+r%95:0; uint8_t b=glyph[k][g]; for(int i=0;i<8;i++)p[c*8+i]=b>>i&1?0xff101010:0xfff8f8f8; } } return 1; }
int nr_cursor(uint8_t*r,int m){return 0;}
int nr_peek(uint8_t*r,int w,int hh){return 0;}
const uint8_t*nr_pixels(int*w,int*hh){*w=W;*hh=H;return px;}
