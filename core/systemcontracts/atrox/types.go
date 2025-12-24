package atrox

import _ "embed"

// contract codes for Atrox upgrade
var (
	//go:embed maculatus/MiniValidatorsContract
	MaculatusMiniValidatorsContract string
	//go:embed maculatus/StakeCreditMiniContract
	MaculatusStakeCreditMiniContract string
)
