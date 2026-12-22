// Deployment fixture only. This file is built outside Flint's module tree
// against the released public Hitch SDK. Neither Flint process gets this
// client, the operator credential, or an assignment discovery loop.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	hitch "github.com/anaregdesign/hitch/sdk"
)

func check(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func config(name string) hitch.DirectConfig {
	dir := "/" + name + "/"
	ca, e := os.ReadFile(dir + "ca.pem")
	check(e)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		log.Fatal("invalid root")
	}
	cert, e := tls.LoadX509KeyPair(dir+"cert.pem", dir+"key.pem")
	check(e)
	cfg := hitch.DirectConfig{Credentials: hitch.Credentials{RootCAs: roots, Certificate: cert}}
	for i := uint64(1); i <= 3; i++ {
		cfg.SeedStores = append(cfg.SeedStores, hitch.SeedStore{StoreID: i, Origin: fmt.Sprintf("https://store-%d:8443", i)})
	}
	return cfg
}

type sample struct {
	Owner       string
	Epoch       uint64
	Lease       int64
	LeaseActive bool
	Next, End   uint64
}

func main() {
	if len(os.Args) != 4 {
		log.Fatal("expected Namespace, partition count, allocation")
	}
	n, err := strconv.Atoi(os.Args[2])
	check(err)
	if n != 2 && n != 9 {
		log.Fatal("unsupported sample")
	}
	action := os.Args[3]
	if action != "inspect" && action != "split" && action != "first" && action != "second" {
		log.Fatal("unsupported assignment")
	}
	client, e := hitch.NewDirectClient(config("coordinator"))
	check(e)
	defer client.Close()
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	pos := make([]hitch.AssignmentPosition, n)
	for i := range pos {
		pos[i] = hitch.AssignmentPosition{Keyspace: "whistle." + os.Args[1], Subscription: hitch.Subscription{TopicID: "flint.events", Group: "flint.events.worker", Partition: uint32(i)}}
	}
	inspect := func() []hitch.AssignmentResult {
		r, e := client.InspectMany(ctx, pos)
		check(e)
		for _, v := range r {
			check(v.Err)
			if !v.Confirmed || v.State == nil || int(v.State.Partitions) != n {
				log.Fatal("missing or unconfirmed membership")
			}
		}
		return r
	}
	states := inspect()
	if action != "inspect" {
		operator, e := hitch.NewDirectMessagingAdmin(config("operator"))
		check(e)
		defer operator.Close()
		// Keep partition 0 unmanaged for a genuine lease expiry. A forced
		// assignment transition would confound abrupt loss with graceful release.
		for i, v := range states {
			if i == 0 {
				if v.State.Assignment != nil {
					log.Fatal("lease sample must remain unmanaged")
				}
				continue
			}
			owner := "scale-1"
			if action == "second" || action == "split" && i%2 == 1 {
				owner = "scale-2"
			}
			s := v.State
			if s.Assignment.GetConsumer() == owner {
				continue
			}
			_, err := operator.Control(ctx, &hitch.ClusterControlRequest{
				Topic: &hitch.ClusterTopicPartition{Keyspace: pos[i].Keyspace, TopicId: pos[i].Subscription.TopicID, Partition: uint32(i)},
				Group: pos[i].Subscription.Group, Reason: "disposable scale sample",
				ExpectedIncarnation: s.Incarnation, ExpectedRevision: s.Revision, RoutingRevision: s.RoutingRevision,
				Action:     hitch.ClusterControlAction_CONTROL_ACTION_ASSIGN,
				Assignment: &hitch.ClusterAssignment{Revision: s.Assignment.GetRevision() + 1, Principal: "whistle-fixture", Consumer: owner},
			})
			check(err)
		}
		states = inspect()
	}
	out := make([]sample, n)
	for i, v := range states {
		s := v.State
		out[i] = sample{s.Owner, s.Epoch, s.LeaseUntilMillis, s.LeaseActive, s.NextOffset, s.EndOffset}
	}
	check(json.NewEncoder(os.Stdout).Encode(out))
}
