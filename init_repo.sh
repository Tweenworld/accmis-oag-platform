#!/usr/bin/env bash
# One-Command Scaffold Script (init_repo.sh)
# Creates the entire accmis-oag-platform directory structure and empty starter files.

if [ "$(basename "$PWD")" != "accmis-oag-platform" ]; then
  mkdir -p accmis-oag-platform && cd accmis-oag-platform || exit 1
fi
[ -d .git ] || git init && \
mkdir -p \
  contracts/{openapi,proto} \
  db/{migrations,queries,seed} \
  services/core-go/{cmd/{api,worker},internal/{db/sqlcgen,vaultpb,domain,workflows,acl}} \
  services/crypto-vault-rust/{.cargo,templates,src} \
  services/ai-voice-python \
  web-portal/src/{styles,types/generated,lib,components,"app/(public)/intake","app/(public)/verify","app/(counter)/triage","app/(advocate)/reply","app/(workbench)/cases","app/(executive)/kpis"} \
  infra/{kong,keycloak,opa,openbao,patroni,backup} \
  scripts \
  tests && \
touch \
  AGENTS.md Makefile docker-compose.yml .env.example .gitignore \
  contracts/openapi/accmis-v1.yaml contracts/proto/vault.proto \
  db/migrations/{001_init_schema.sql,002_quarterly_views.sql} \
  db/queries/{complaints.sql,cogs_sanctions.sql,ledger_audit.sql} \
  db/reference/003_kenya_baseline.sql \
  services/core-go/{Dockerfile,go.mod,sqlc.yaml} \
  services/core-go/cmd/{api,worker}/main.go \
  services/core-go/internal/db/rls_tx.go \
  services/core-go/internal/domain/{intake_dedup,crisis_guard,triage_jurisdiction,allocation_wellness,cogs_clearance,ihadr_ledger,succession_orphan,tribunal_commission,ussd_csat,legacy_migration,admin_nocode}.go \
  services/core-go/internal/workflows/{preliminary_inquiry,ihadr_settlement,cogs_workflow,archival_lifecycle}.go \
  services/core-go/internal/acl/{adapters,circuit_breaker,simulator}.go \
  services/crypto-vault-rust/{Dockerfile,Cargo.toml,build.rs,.cargo/config.toml} \
  services/crypto-vault-rust/templates/{sec106b_certificate,cogs_certificate,cogs_refusal,s53_notice,affidavit_of_charge,kenya_gazette}.typ \
  services/crypto-vault-rust/src/{main,cdr_sanitizer,sec106b_sealer,cogs_signer,privacy_scrubber,dlp_watermark,oais_packager}.rs \
  services/ai-voice-python/{Dockerfile,pyproject.toml,worker_main.py,stt_tts_pipeline.py,ocr_forensics.py,semantic_embedder.py,active_learning.py} \
  web-portal/{Dockerfile,package.json,next.config.ts} \
  web-portal/src/{proxy.ts,styles/tokens.css,types/generated/accmis-api.d.ts,lib/api-client.ts,lib/offline-queue.ts} \
  web-portal/src/components/{DynamicIslandSync,VoiceIntakeRecorder,KSLSignLanguagePiP,MobileDocStitcher,TiledDLPViewer,AgencySimulatorDrawer}.tsx \
  web-portal/src/app/layout.tsx \
  web-portal/src/app/"(public)"/{intake,verify}/page.tsx \
  web-portal/src/app/"(counter)"/triage/page.tsx \
  web-portal/src/app/"(advocate)"/reply/page.tsx \
  web-portal/src/app/"(workbench)"/cases/page.tsx \
  web-portal/src/app/"(executive)"/kpis/page.tsx \
  infra/kong/kong.yml infra/keycloak/realm-accmis.json infra/opa/ethical_wall.rego \
  infra/openbao/init-kms.sh infra/patroni/patroni-ha.yml infra/backup/airgap_pull.sh \
  scripts/{bootstrap_models.sh,generate_synthetic_receipts.py} \
  tests/{go.mod,fitness_invariants_test.go,temporal_timetravel_test.go} && \
echo "✅ accmis-oag-platform scaffolded cleanly!"