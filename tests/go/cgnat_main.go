package main
import ("fmt";"net";"os")
func isCGNAT(ip net.IP) bool { ip4 := ip.To4(); return ip4 != nil && ip4[0]==100 && ip4[1]>=64 && ip4[1]<=127 }
func main(){
 pass,tot:=0,0
 T:=func(n string,c bool){tot++; if c{pass++;fmt.Println("PASS ",n)}else{fmt.Println("FAIL ",n)}}
 T("Tailscale 100.64.x is CGNAT", isCGNAT(net.ParseIP("100.64.1.2")))
 T("100.100.100.100 (tailscale DNS) CGNAT", isCGNAT(net.ParseIP("100.100.100.100")))
 T("100.127.255.255 CGNAT", isCGNAT(net.ParseIP("100.127.255.255")))
 T("100.63.x NOT CGNAT", !isCGNAT(net.ParseIP("100.63.0.1")))
 T("100.128.x NOT CGNAT", !isCGNAT(net.ParseIP("100.128.0.1")))
 T("normal LAN 192.168.1.5 not CGNAT", !isCGNAT(net.ParseIP("192.168.1.5")))
 T("10.0.0.5 not CGNAT", !isCGNAT(net.ParseIP("10.0.0.5")))
 T("public 8.8.8.8 not CGNAT", !isCGNAT(net.ParseIP("8.8.8.8")))
 T("100.x in CGNAT exact boundary 100.64.0.0", isCGNAT(net.ParseIP("100.64.0.0")))
 fmt.Printf("\n%d/%d passed\n",pass,tot); if pass!=tot{os.Exit(1)}
}
