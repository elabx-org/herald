package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/elabx-org/herald/internal/config"
	"github.com/elabx-org/herald/internal/provisioner"
)

type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*l = append(*l, s)
		}
	}
	return nil
}

const newKeyUsage = `usage: herald new-key NAME --vault VAULT --item ITEM --allow op://VAULT/ITEM/FIELD [--allow ...] [--can materialize] [--stacks a,b] [--keys-file PATH]

Creates a scoped API key. The token is generated here, saved to 1Password as op://VAULT/ITEM/password
(the item must not exist yet), and never printed. Its SHA-256 is added to the keys file
(HERALD_KEYS_FILE, else /data/keys.yaml). Restart Herald to load the new key.
`

// runNewKey is `herald new-key`. newProv builds the 1Password provisioner (nil = not configured).
func runNewKey(args []string, stdout, stderr io.Writer, newProv func() (provisioner.Provisionable, error)) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, newKeyUsage)
		return 2
	}
	name := args[0]
	fs := flag.NewFlagSet("new-key", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, newKeyUsage) }
	vault := fs.String("vault", "", "1Password vault to save the token in")
	item := fs.String("item", "", "new 1Password item title for the token")
	keysFile := fs.String("keys-file", "", "keys file (default: $HERALD_KEYS_FILE or /data/keys.yaml)")
	var allow, can, stacks listFlag
	fs.Var(&allow, "allow", "op:// prefix the key may read (repeatable)")
	fs.Var(&can, "can", "capabilities: materialize, provision, rotate, admin (default materialize)")
	fs.Var(&stacks, "stacks", "stacks the key may materialize for (default: NAME)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n%s", fs.Arg(0), newKeyUsage)
		return 2
	}
	if *vault == "" || *item == "" {
		fmt.Fprint(stderr, "--vault and --item are required\n"+newKeyUsage)
		return 2
	}
	if len(can) == 0 {
		can = listFlag{"materialize"}
	}
	path := *keysFile
	if path == "" {
		path = os.Getenv("HERALD_KEYS_FILE")
	}
	if path == "" {
		path = "/data/keys.yaml"
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		fmt.Fprintf(stderr, "generate token: %v\n", err)
		return 1
	}
	token := "hk_" + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	key := config.KeyConfig{Name: name, TokenSHA256: hex.EncodeToString(sum[:]), AllowRefs: allow, Stacks: stacks, Can: can}

	// Check everything that can be checked before anything is written to 1Password.
	if err := config.CheckNewKey(path, key); err != nil {
		fmt.Fprintf(stderr, "new-key: %v\n", err)
		return 1
	}
	prov, err := newProv()
	if err != nil || prov == nil {
		fmt.Fprintf(stderr, "new-key: 1Password provisioning isn't configured (OP_CONNECT_SERVER_URL + OP_CONNECT_TOKEN, or OP_PROVISION_TOKEN): %v\n", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := prov.Provision(ctx, provisioner.ProvisionRequest{
		Vault:      *vault,
		Item:       *item,
		Fields:     map[string]provisioner.FieldSpec{"password": {Value: token, Concealed: true}},
		CreateOnly: true,
	})
	if err != nil {
		if errors.Is(err, provisioner.ErrItemExists) {
			fmt.Fprintf(stderr, "new-key: %v — choose another --item (nothing was changed)\n", err)
		} else {
			fmt.Fprintf(stderr, "new-key: saving the token to 1Password failed (nothing was changed): %v\n", err)
		}
		return 1
	}
	ref := res.Refs["password"]
	if ref == "" {
		ref = fmt.Sprintf("op://%s/%s/password", *vault, *item)
	}

	entry, _ := config.FormatKey(key)
	if err := config.AppendKey(path, key); err != nil {
		fmt.Fprintf(stderr, "new-key: token saved to %s, but the keys file wasn't updated: %v\nAdd this under keys: yourself:\n%s", ref, err, entry)
		return 1
	}
	fmt.Fprintf(stdout, "Key %q created.\n  token:     saved to %s (not shown)\n  keys file: %s\n%s\nRestart Herald to load it.\n", name, ref, path, entry)
	return 0
}
