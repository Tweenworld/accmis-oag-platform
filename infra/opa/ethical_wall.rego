package accmis.authz

import rego.v1

default allow := false

default reason := "DENIED_BY_DEFAULT_ETHICAL_WALL"

# Standard files are accessible to authorized OAG/ACC staff roles
allow if {
	input.resource.security_tier == "STANDARD"
	input.subject.role in {"CLERK", "COUNSEL", "PROSECUTOR", "MEDIATOR", "SUPERVISOR", "COMMISSIONER", "AUDITOR", "ADMIN"}
	reason_msg := "ALLOWED_STANDARD_STAFF"
	count(reason_msg) > 0
}

# VIP / Judicial Nominee files (R29) require FIDO2 WebAuthn MFA (acr == "fido2")
# and either panel membership or 2-person Break-Glass approval (R30)
allow if {
	input.resource.security_tier == "RESTRICTED_ETHICAL_WALL"
	input.subject.acr == "fido2"
	input.subject.sub in input.resource.ethical_wall_panel_subs
}

allow if {
	input.resource.security_tier == "RESTRICTED_ETHICAL_WALL"
	input.subject.acr == "fido2"
	input.resource.break_glass_approver_sub != ""
	input.resource.break_glass_approver_sub != input.subject.sub
}

reason := "ALLOWED_ETHICAL_WALL_FIDO2" if {
	allow
	input.resource.security_tier == "RESTRICTED_ETHICAL_WALL"
} else := "ALLOWED_STANDARD_STAFF" if {
	allow
} else := "ERR_STEP_UP_MFA_REQUIRED" if {
	input.resource.security_tier == "RESTRICTED_ETHICAL_WALL"
	input.subject.acr != "fido2"
} else := "ERR_DUAL_CUSTODY_REQUIRED" if {
	input.resource.security_tier == "RESTRICTED_ETHICAL_WALL"
}

