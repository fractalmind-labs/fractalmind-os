package config

import (
	"os"

	"gopkg.in/yaml.v3"
)

// Config is the sentinel.yaml configuration.
type Config struct {
	Identity    IdentityConfig    `yaml:"identity"`
	Roles       RolesConfig       `yaml:"roles"`
	Coordinator CoordinatorConfig `yaml:"coordinator"`
	Agents      AgentsConfig      `yaml:"agents"`
	Heartbeat   HeartbeatConfig   `yaml:"heartbeat"`
	SUI         SUIConfig         `yaml:"sui"`
	WireGuard   WireGuardConfig   `yaml:"wireguard"`
	STUN        STUNConfig        `yaml:"stun"`
	Sponsor     SponsorConfig     `yaml:"sponsor"`
	Relay       RelayConfig       `yaml:"relay"`
	Desktop     DesktopConfig     `yaml:"desktop"`
	Runtime     RuntimeConfig     `yaml:"runtime"`
	Security    SecurityConfig    `yaml:"security"`
	Channels    ChannelsConfig    `yaml:"channels"`

	// Gateway config is the worker-side transport target.
	// Workers connect to the coordinator envd WebSocket at this URL.
	Gateway GatewayConfig `yaml:"gateway"`
}

// ChannelsConfig is where this Host keeps the sealed credentials of the chat
// channels it is bound to. Which channels those are comes from the chain.
type ChannelsConfig struct {
	// StateDir holds one sealed file per channel. Only this Host's encryption
	// key opens them. Empty uses ~/.fractalmind/envd/channels.
	StateDir string `yaml:"state_dir"`
	// GatewayCommand is the fractalbot executable that runs the channels, and
	// GatewayConfig its configuration file with a hosted section. Without them
	// this Host keeps and answers for its channels but runs none.
	GatewayCommand string `yaml:"gateway_command"`
	GatewayConfig  string `yaml:"gateway_config"`
}

// DesktopConfig points the worker at its local envd-desktop server so the
// coordinator can relay remote-desktop signaling over the control channel,
// removing the need for a public tunnel to the desktop server.
type DesktopConfig struct {
	// LocalAddr is the base URL of the local envd-desktop server, e.g.
	// http://127.0.0.1:8090. Empty disables desktop signaling relay.
	LocalAddr string `yaml:"local_addr"`
	// Token is the envd-desktop server's bearer token, injected by the worker
	// so the console never needs it.
	Token string `yaml:"token"`
	// Command, when set, makes the worker supervise envd-desktop as a direct
	// child. This preserves the worker's macOS launch identity and removes the
	// need for an AI/operator to restart the desktop process.
	Command string   `yaml:"command"`
	Args    []string `yaml:"args"`
	// RestartDelay controls how quickly an exited or unhealthy desktop is
	// relaunched. Health checks use LocalAddr + /healthz.
	RestartDelay        string `yaml:"restart_delay"`
	HealthCheckInterval string `yaml:"health_check_interval"`
	HealthCheckTimeout  string `yaml:"health_check_timeout"`
	UnhealthyThreshold  int    `yaml:"unhealthy_threshold"`
}

// RolesConfig controls which roles this envd node enables.
// relay and stun are auto-detected (public IP) unless explicitly set.
type RolesConfig struct {
	Coordinator bool  `yaml:"coordinator"`
	Sponsor     bool  `yaml:"sponsor"`
	Relay       *bool `yaml:"relay"`       // nil = auto-detect, true/false = override
	StunServer  *bool `yaml:"stun_server"` // nil = auto-detect, true/false = override
}

type CoordinatorConfig struct {
	BindingID  string `yaml:"binding_id"` // chain protocol CoordinatorBinding, required for the v0.2.0 chain runtime
	ListenAddr string `yaml:"listen_addr"`
	APIToken   string `yaml:"api_token"`
	// AllowedSigners, when non-empty, restricts which verified worker SUI
	// addresses may register on the control channel. Empty = any authenticated
	// identity accepted.
	AllowedSigners []string `yaml:"allowed_signers"`
}

type GatewayConfig struct {
	URL               string `yaml:"url"`
	ReconnectInterval string `yaml:"reconnect_interval"`
	// CoordinatorAddress pins the coordinator's SUI address the worker will
	// accept on the control channel. Strongly recommended: without it a spoofed
	// gateway can still be accepted (MITM), though it is authenticated on first
	// sight.
	CoordinatorAddress string `yaml:"coordinator_address"`
}

type IdentityConfig struct {
	// KeyProfile names this Host's private keys in the OS credential store.
	KeyProfile string `yaml:"key_profile"`
	// SecretServiceCollection explicitly selects a provisioned Linux collection.
	// Empty retains the dedicated fractalmind collection; no fallback is allowed.
	SecretServiceCollection string `yaml:"secret_service_collection"`
	// KeyStore is "native" (default, the OS credential store) or "file":
	// owner-only files in KeyDir, for test and development Hosts where an OS
	// credential prompt cannot be answered.
	KeyStore string `yaml:"key_store"`
	KeyDir   string `yaml:"key_dir"`
	HostID   string `yaml:"host_id"`
	Hostname string `yaml:"hostname"`
	// DesktopURL is the public URL of this node's envd-desktop server (e.g. a
	// tunnel). When set, the worker advertises it on register so a console can
	// open the remote desktop without the operator pasting the URL.
	DesktopURL string `yaml:"desktop_url"`
}

type AgentsConfig struct {
	ScanMethod         string `yaml:"scan_method"`
	TmuxSocket         string `yaml:"tmux_socket"`
	ScanInterval       string `yaml:"scan_interval"`
	AutoRestart        bool   `yaml:"auto_restart"`
	MaxRestartAttempts int    `yaml:"max_restart_attempts"`
	// AllowShell gates the arbitrary `shell` command (bash -c). Default false:
	// the worker refuses remote shell unless an operator opts in.
	AllowShell bool `yaml:"allow_shell"`
	// ShellAllowlist, when non-empty, restricts `shell` to commands whose first
	// token (argv[0]) is listed. Empty with AllowShell=true means any command.
	ShellAllowlist []string `yaml:"shell_allowlist"`
	// ShellTimeout bounds remote shell execution so a stuck child process cannot
	// block the worker command channel indefinitely. Default: 15s.
	ShellTimeout string `yaml:"shell_timeout"`
}

// SecurityConfig controls what a node accepts on its command channel.
type SecurityConfig struct {
	// RequireSignedCommands gates whether commands must arrive as a signed
	// NodeCommand. It defaults to true and is fail-closed: an unset value (nil)
	// keeps the legacy unsigned commands (status, restart, logs, kill, shell)
	// rejected, so a node that never mentions this key stays locked down.
	//
	// Setting it to false restores the pre-v0.2.0 command surface for
	// deployments that still drive a node through the legacy envelope. Any
	// holder of the coordinator bearer token can then run those commands on this
	// node, so enable it only on a control plane you fully trust.
	RequireSignedCommands *bool `yaml:"require_signed_commands"`
}

// RequireSignedCommands reports whether this node accepts only signed
// NodeCommand intents. An unset value defaults to true so a config that omits
// the key — or one built in code without going through DefaultConfig — cannot
// silently open the unsigned command path.
func (c *Config) RequireSignedCommands() bool {
	if c == nil || c.Security.RequireSignedCommands == nil {
		return true
	}
	return *c.Security.RequireSignedCommands
}

type HeartbeatConfig struct {
	Interval string `yaml:"interval"`
}

type SUIConfig struct {
	HostConnectionEnabled     bool   `yaml:"host_connection_enabled"` // Native Host keys and chain-bound control channel, independent of execution adapter
	Network                   string `yaml:"network"`
	ChainIdentifier           string `yaml:"chain_identifier"`
	HostJoinGasBudget         uint64 `yaml:"host_join_gas_budget"`
	Enabled                   bool   `yaml:"enabled"`
	RPC                       string `yaml:"rpc"` // gRPC fullnode endpoint
	GraphQLURL                string `yaml:"graphql_url"`
	KeypairPath               string `yaml:"keypair_path"`
	PackageID                 string `yaml:"package_id"`
	ProtocolPackageID         string `yaml:"protocol_package_id"`
	ProtocolRegistryID        string `yaml:"protocol_registry_id"`
	ProtocolOriginalPackageID string `yaml:"protocol_original_package_id"`
	OkrPackageID              string `yaml:"okr_package_id"`
	OkrOriginalPackageID      string `yaml:"okr_original_package_id"`
	DirectPackageID           string `yaml:"direct_package_id"`
	DirectOriginalPackageID   string `yaml:"direct_original_package_id"`
	// Links between Agents (#47). Empty means Agents cannot ask each other here.
	CollaborationPackageID         string `yaml:"collaboration_package_id"`
	CollaborationOriginalPackageID string `yaml:"collaboration_original_package_id"`
	CollaborationRegistryID        string `yaml:"collaboration_registry_id"`
	// Chat channels (#42), in the same package. Empty means this Host runs none.
	ChannelDirectoryID string `yaml:"channel_directory_id"`
	RegistryID         string `yaml:"registry_id"`
	OrgID              string `yaml:"org_id"`
	CertID             string `yaml:"cert_id"`
	PollInterval       string `yaml:"poll_interval"`
}

// RuntimeConfig enables the chain-authorized command path. Local result or
// authority files are not accepted as production persistence.
type RuntimeConfig struct {
	Enabled         bool              `yaml:"enabled"`
	AdapterKind     string            `yaml:"adapter_kind"` // observation (default) or native-file-agent
	Workspaces      map[string]string `yaml:"workspaces"`   // physical instance bindings, not authority
	AdapterCommand  string            `yaml:"adapter_command"`
	AdapterArgs     []string          `yaml:"adapter_args"`
	ResultGasBudget uint64            `yaml:"result_gas_budget"`
	Model           ModelConfig       `yaml:"model"`
	ChainQueue      bool              `yaml:"chain_queue"` // explicitly published encrypted deliveries only
	// HealthProbes are fixed read-only checks a signed node-wide "health"
	// observation runs instead of asking the Agent runtime. The command cannot
	// choose or change them; only this file does.
	HealthProbes []HealthProbeConfig `yaml:"health_probes"`
}

type HealthProbeConfig struct {
	Name           string   `yaml:"name"`
	Argv           []string `yaml:"argv"`
	Dir            string   `yaml:"dir"`
	TimeoutSeconds int      `yaml:"timeout_seconds"`
}

// Enabling this sends signed messages and approved file-task observations to
// this Host-selected provider. Credentials are process environment only.
type ModelConfig struct {
	Enabled        bool   `yaml:"enabled"`
	Protocol       string `yaml:"protocol"` // anthropic-messages (default) or ollama
	APIBase        string `yaml:"api_base"`
	APIKeyEnv      string `yaml:"api_key_env"`
	Name           string `yaml:"name"`
	MaxTokens      int    `yaml:"max_tokens"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
	MaxRequests    int    `yaml:"max_requests"`
}

// SponsorConfig configures the built-in gas sponsorship role.
// Only used when roles.sponsor=true.
type SponsorConfig struct {
	OrgWalletPath   string   `yaml:"org_wallet_path"`
	MaxGasPerTx     uint64   `yaml:"max_gas_per_tx"`
	DailyGasLimit   uint64   `yaml:"daily_gas_limit"`
	AllowedPackages []string `yaml:"allowed_packages"`
}

// RelayConfig controls the relay/STUN server behavior.
// Relay and STUN server auto-enable when a public IP is detected.
type RelayConfig struct {
	ListenPort     int    `yaml:"listen_port"`
	MaxConnections int    `yaml:"max_connections"`
	BandwidthLimit string `yaml:"bandwidth_limit"`
	Region         string `yaml:"region"`
	ISP            string `yaml:"isp"`

	// TCP fallback: WSS relay for UDP-restricted networks (Issue #8)
	TCPFallback     bool   `yaml:"tcp_fallback"`      // Enable WSS fallback when UDP fails
	RelayURL        string `yaml:"relay_url"`         // WSS relay endpoint (e.g., "wss://relay.example.com/wg-relay")
	WSSListenPort   int    `yaml:"wss_listen_port"`   // WSS server port for relay nodes (default: 443)
	WSSExternalPort int    `yaml:"wss_external_port"` // External WSS port for relay_addr (e.g., 443 when iptables redirects 443→8443)
	WSSCertFile     string `yaml:"wss_cert_file"`     // TLS certificate file (if empty, plain HTTP — requires reverse proxy for TLS)
	WSSKeyFile      string `yaml:"wss_key_file"`      // TLS private key file
	WSSPortMin      int    `yaml:"wss_port_min"`      // UDP port pool start for WSS clients (default: 51900)
	WSSPortMax      int    `yaml:"wss_port_max"`      // UDP port pool end for WSS clients (default: 51999)
}

type WireGuardConfig struct {
	Enabled       bool   `yaml:"enabled"`
	InterfaceName string `yaml:"interface_name"`
	ListenPort    int    `yaml:"listen_port"`
	KeypairPath   string `yaml:"keypair_path"`
	Address       string `yaml:"address"`
}

type STUNConfig struct {
	Enabled     bool     `yaml:"enabled"`
	Servers     []string `yaml:"servers"`
	BindAddress string   `yaml:"bind_address"` // optional: bind STUN probes to this local address (useful when VPN is active)
}

// DefaultConfig returns a config with sensible defaults.
func DefaultConfig() *Config {
	hostname, _ := os.Hostname()
	return &Config{
		Gateway: GatewayConfig{
			URL:               "ws://localhost:8080/ws",
			ReconnectInterval: "5s",
		},
		Identity: IdentityConfig{
			KeyProfile: "default",
			HostID:     "",
			Hostname:   hostname,
		},
		Roles: RolesConfig{
			Coordinator: false,
			Sponsor:     false,
			Relay:       nil, // auto-detect
			StunServer:  nil, // auto-detect
		},
		Coordinator: CoordinatorConfig{
			ListenAddr: ":8080",
		},
		Agents: AgentsConfig{
			ScanMethod:         "tmux",
			ScanInterval:       "10s",
			AutoRestart:        true,
			MaxRestartAttempts: 3,
		},
		Heartbeat: HeartbeatConfig{
			Interval: "30s",
		},
		Desktop: DesktopConfig{
			RestartDelay:        "2s",
			HealthCheckInterval: "10s",
			HealthCheckTimeout:  "3s",
			UnhealthyThreshold:  3,
		},
		SUI: SUIConfig{
			Network:           "testnet",
			HostJoinGasBudget: 200000000,
			Enabled:           false,
			RPC:               "https://fullnode.testnet.sui.io:443",
			GraphQLURL:        "", // inferred for official fullnodes; set explicitly for custom nodes
			KeypairPath:       "~/.sui/envd.key",
			PollInterval:      "30s",
		},
		WireGuard: WireGuardConfig{
			Enabled:       false,
			InterfaceName: "wg0",
			ListenPort:    51820,
			KeypairPath:   "~/.wireguard/envd.key",
		},
		STUN: STUNConfig{
			Enabled: false,
			Servers: []string{
				"stun:stun.l.google.com:19302",
				"stun:stun1.l.google.com:19302",
			},
		},
		Sponsor: SponsorConfig{
			MaxGasPerTx:   10_000_000,  // 0.01 SUI
			DailyGasLimit: 100_000_000, // 0.1 SUI
		},
		Relay: RelayConfig{
			ListenPort:     3478,
			MaxConnections: 100,
			WSSListenPort:  443,
			WSSPortMin:     51900,
			WSSPortMax:     51999,
		},
	}
}

// Load reads a YAML config file and merges with defaults.
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}
