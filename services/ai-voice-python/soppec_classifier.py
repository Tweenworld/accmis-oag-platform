"""R02 / R44 zero-shot SOPPEC suggestion by nearest bilingual prototype (BGE-M3 cosine).

* Codes are exactly the canonical set in `complaint_allegations.soppec_code` (001_init_schema.sql)
  minus NO_ACC_RESPONSE, which only the 14-day s.53 Temporal timer may append (R02). The
  previous revision suggested five codes that do not exist in the schema.
* Each code has English and Kiswahili prototypes; a code scores by its best prototype.
* Confidence is a temperature-scaled softmax over code scores (the usual scoring for
  contrastively-trained embedders). It is a ranking signal, not a calibrated probability, so the
  result also reports the raw similarity and top-1/top-2 margin, and low-margin suggestions are
  routed to a human. State Counsel overrides feed the R44 gold-standard set (active_learning).
"""

from __future__ import annotations

import math
import threading
from dataclasses import dataclass
from typing import Final

from semantic_embedder import SemanticEmbedder

CANONICAL_SOPPEC_CODES: Final[frozenset[str]] = frozenset({
    "WITHHOLDING_FUNDS", "FAILURE_TO_ACCOUNT", "FAILURE_RENDER_SERVICES", "FAILURE_INFORM_CLIENTS",
    "LACK_OF_INTEGRITY", "OVERCHARGING", "WITHOUT_INSTRUCTIONS", "WITHHOLDING_DOCUMENTS",
    "BREACH_UNDERTAKING", "NO_PRACTISING_CERT", "DISHONOURED_CHEQUE", "NO_ACC_RESPONSE",
    "CONFLICT_OF_INTEREST",
})
SYSTEM_ONLY_CODES: Final[frozenset[str]] = frozenset({"NO_ACC_RESPONSE"})

PROTOTYPES: Final[dict[str, tuple[str, ...]]] = {
    "WITHHOLDING_FUNDS": (
        "advocate withheld client settlement money compensation deposit proceeds of sale not remitted",
        "wakili amezuia pesa za mteja fidia na malipo ya mauzo ya shamba hajanilipa",
    ),
    "FAILURE_TO_ACCOUNT": (
        "advocate refused to render statement of account for client money received ledger breakdown",
        "wakili amekataa kutoa hesabu ya pesa alizopokea kwa niaba yangu",
    ),
    "FAILURE_RENDER_SERVICES": (
        "paid legal fees but the advocate failed to render any legal service did no work and disappeared",
        "nililipa ada lakini wakili hakufanya kazi yoyote na ametoweka",
    ),
    "FAILURE_INFORM_CLIENTS": (
        "advocate failed to inform client about case progress hearing dates or judgment",
        "wakili hanijulishi maendeleo ya kesi wala tarehe za kusikilizwa",
    ),
    "LACK_OF_INTEGRITY": (
        "dishonest advocate fraud forgery misrepresentation lied to the client",
        "wakili ni mdanganyifu ameghushi hati na kunidanganya",
    ),
    "OVERCHARGING": (
        "advocate charged exorbitant excessive legal fees beyond the Advocates Remuneration Order",
        "wakili ametoza ada kubwa kupita kiasi",
    ),
    "WITHOUT_INSTRUCTIONS": (
        "advocate acted without client instructions settled withdrew or filed the case without consent",
        "wakili alifanya maamuzi kwenye kesi bila maagizo wala idhini yangu",
    ),
    "WITHHOLDING_DOCUMENTS": (
        "advocate refused to release client documents original title deed and case file",
        "wakili amekataa kunirudishia hati miliki na faili langu",
    ),
    "BREACH_UNDERTAKING": (
        "advocate breached a professional undertaking given to a bank another advocate or party",
        "wakili amevunja ahadi ya kitaaluma aliyotoa kwa benki",
    ),
    "NO_PRACTISING_CERT": (
        "person practised law without a valid practising certificate unqualified person posing as advocate",
        "anafanya kazi ya uwakili bila cheti halali cha kufanya kazi",
    ),
    "DISHONOURED_CHEQUE": (
        "advocate issued a bounced dishonoured cheque returned for insufficient funds",
        "wakili alinipa hundi iliyokataliwa na benki kwa kukosa pesa",
    ),
    "CONFLICT_OF_INTEREST": (
        "advocate acted for the opposing party conflict of interest misused confidential information",
        "wakili anamwakilisha mpinzani wangu mgongano wa maslahi",
    ),
}
assert set(PROTOTYPES) == CANONICAL_SOPPEC_CODES - SYSTEM_ONLY_CODES

SOFTMAX_TEMPERATURE: Final[float] = 0.05
REVIEW_MIN_SIMILARITY: Final[float] = 0.35
REVIEW_MIN_MARGIN: Final[float] = 0.03
REVIEW_MIN_CONFIDENCE: Final[float] = 0.45


@dataclass(frozen=True, slots=True)
class SoppecSuggestion:
    suggested_code: str
    confidence: float
    similarity: float
    margin: float
    candidates: list[dict[str, float | str]]
    requires_review: bool


class SoppecClassifier:
    def __init__(self, embedder: SemanticEmbedder) -> None:
        self._embedder = embedder
        self._lock = threading.Lock()
        self._cache: tuple[str, list[tuple[str, list[float]]]] | None = None

    def _prototypes(self) -> list[tuple[str, list[float]]]:
        model_id = self._embedder.model_id
        cached = self._cache
        if cached is not None and cached[0] == model_id:
            return cached[1]
        with self._lock:
            if self._cache is None or self._cache[0] != model_id:
                labels = [(code, text) for code, texts in PROTOTYPES.items() for text in texts]
                vectors = self._embedder.embed_many([text for _code, text in labels])
                self._cache = (model_id, [(code, e.vector) for (code, _t), e in zip(labels, vectors, strict=False)])
            return self._cache[1]

    def suggest(self, query_vec: list[float]) -> SoppecSuggestion:
        best: dict[str, float] = {}
        for code, proto in self._prototypes():
            sim = math.fsum(a * b for a, b in zip(query_vec, proto, strict=False))
            if sim > best.get(code, -2.0):
                best[code] = sim

        ranked = sorted(best.items(), key=lambda kv: kv[1], reverse=True)
        top = ranked[0][1]
        exps = {code: math.exp((sim - top) / SOFTMAX_TEMPERATURE) for code, sim in ranked}
        total = math.fsum(exps.values())
        (code1, sim1), (_code2, sim2) = ranked[0], ranked[1]
        margin = sim1 - sim2
        confidence = round(exps[code1] / total, 3)  # fits NUMERIC(4,3) ai_confidence_score
        return SoppecSuggestion(
            suggested_code=code1,
            confidence=confidence,
            similarity=round(sim1, 4),
            margin=round(margin, 4),
            candidates=[
                {
                    "code": code,
                    "confidence": round(exps[code] / total, 3),
                    "similarity": round(sim, 4),
                }
                for code, sim in ranked[:3]
            ],
            requires_review=(
                confidence < REVIEW_MIN_CONFIDENCE
                or sim1 < REVIEW_MIN_SIMILARITY
                or margin < REVIEW_MIN_MARGIN
            ),
        )

    def suggest_text(self, text: str) -> SoppecSuggestion:
        """Convenience path for callers that only have text (tests, batch re-scoring)."""
        return self.suggest(self._embedder.embed(text).vector)
