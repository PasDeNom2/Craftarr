package servers

import (
	"context"
	"net"
	"testing"
)

func TestGateway(t *testing.T) {
	const routes = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth1\t000016AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n" +
		"eth0\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n"
	if g := gateway(routes); g != "172.17.0.1" {
		t.Error(g)
	}
	if g := gateway("Iface\tDestination\n"); g != "" {
		t.Error(g)
	}
}

func TestProbe(t *testing.T) {
	old := machine
	defer func() { machine = old }()
	machine = func() string { return "127.0.0.1" }
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if !probe(context.Background(), port) {
		t.Error("port occupé jugé libre")
	}
	l.Close()
	if probe(context.Background(), port) {
		t.Error("port libre jugé occupé")
	}
}

// Un port occupé par un autre programme : jamais choisi, et le serveur ne démarre pas dessus en se croyant joignable.
func TestPortTakenByAnotherProgram(t *testing.T) {
	old := probe
	defer func() { probe = old }()
	busy := map[int]bool{25565: true, 25566: true, 25999: true}
	probe = func(_ context.Context, p int) bool { return busy[p] }
	l := newLab(t)
	close(l.stop)
	ctx := context.Background()
	if p, err := l.m.FreePort(ctx, 25565); err != nil || p != 25567 {
		t.Errorf("port choisi : %d %v", p, err)
	}
	if err := l.m.Start(ctx, l.id); err != ErrPortBusy || l.count("start") != 0 {
		t.Fatal(err, l.calls)
	}
	l.state(Error, "Démarrage impossible : "+ErrPortBusy.Error())
	delete(busy, 25999)
	if err := l.m.Start(ctx, l.id); err != nil || l.count("start") != 1 {
		t.Fatal(err, l.calls)
	}
	// publié par un serveur de Craftarr : ce n'est pas un autre programme
	l.published = 25600
	busy[25600] = true
	if l.m.PortBusy(ctx, 25600) || !l.m.PortBusy(ctx, 25565) {
		t.Error("port d'un serveur de Craftarr")
	}
}
