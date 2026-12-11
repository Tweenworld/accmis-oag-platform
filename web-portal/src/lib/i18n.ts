/*
 * Every user-visible string lives here.
 *
 * - English is the reference text.
 * - Every Kiswahili and Sheng string is a draft and carries `needsReview: true` until a native
 *   speaker signs it off. `countStringsNeedingReview()` reports how many are outstanding.
 * - Sheng is provided only for a few plain interface phrases. Everything else falls back to
 *   Kiswahili and the UI says so; no Sheng legal terms are invented here.
 * - Staff-only screens are English-only for now (entries without `sw`).
 * - Text stating a legal consequence is never written here; it must come from the server or a
 *   counsel-approved copy file.
 */

export type Lang = "en" | "sw" | "sheng";
export const LANGS: readonly Lang[] = ["en", "sw", "sheng"];

interface Reviewed {
  readonly text: string;
  readonly needsReview: true;
}

interface Entry {
  readonly en: string;
  readonly sw?: Reviewed;
  readonly sheng?: Reviewed;
}

const r = (text: string): Reviewed => ({ text, needsReview: true });

const STRINGS = {
  // ---------------------------------------------------------------- shared
  "lang.label": { en: "Language", sw: r("Lugha"), sheng: r("Lugha") },
  "lang.en": { en: "English", sw: r("Kiingereza"), sheng: r("Kizungu") },
  "lang.sw": { en: "Kiswahili", sw: r("Kiswahili"), sheng: r("Kiswahili") },
  "lang.sheng": { en: "Sheng", sw: r("Sheng"), sheng: r("Sheng") },
  "lang.shengFallback": {
    en: "",
    sw: r(""),
    sheng: r("Toleo la Sheng bado halijakamilika. Maandishi yanaonyeshwa kwa Kiswahili."),
  },
  "common.next": { en: "Next", sw: r("Endelea"), sheng: r("Songa mbele") },
  "common.back": { en: "Back", sw: r("Rudi nyuma"), sheng: r("Rudi") },
  "common.edit": { en: "Edit", sw: r("Badilisha"), sheng: r("Badilisha") },
  "common.retry": { en: "Try again", sw: r("Jaribu tena"), sheng: r("Jaribu tena") },
  "common.close": { en: "Close", sw: r("Funga"), sheng: r("Funga") },
  "common.print": { en: "Print or save receipt", sw: r("Chapisha au hifadhi stakabadhi") },
  "common.loading": { en: "Loading…", sw: r("Inapakia…") },
  "common.required": { en: "required", sw: r("lazima") },
  "common.errorSummary": {
    en: "There is a problem",
    sw: r("Kuna tatizo"),
  },
  "common.step": { en: "Step {n} of {total}", sw: r("Hatua {n} kati ya {total}") },
  "common.notProvided": { en: "Not provided by the server", sw: r("Seva haijatoa taarifa hii") },
  "common.reloadWarning": {
    en: "Your entries are kept only on this page. If you reload the page or lose your connection before submitting, unsaved entries will be lost.",
    sw: r(
      "Taarifa zako zimehifadhiwa kwenye ukurasa huu tu. Ukipakia upya ukurasa au mtandao ukikatika kabla ya kutuma, taarifa ambazo hazijatumwa zitapotea.",
    ),
  },

  // ---------------------------------------------------------------- status badge defaults
  "status.valid": { en: "Valid", sw: r("Halali") },
  "status.invalid": { en: "Not valid", sw: r("Si halali") },
  "status.sanctioned": { en: "Sanctioned", sw: r("Ameadhibiwa") },
  "status.expired": { en: "Expired", sw: r("Muda umekwisha") },
  "status.notFound": { en: "Not found", sw: r("Haikupatikana") },
  "status.unknown": { en: "Could not check right now", sw: r("Haikuweza kuthibitishwa sasa") },
  "status.privileged": { en: "Without Prejudice room", sw: r("Chumba cha Bila Kuathiri") },
  "status.online": { en: "Online", sw: r("Mtandaoni") },
  "status.offline": { en: "Offline · {count} queued", sw: r("Nje ya mtandao · {count} zinasubiri") },
  "status.pending": { en: "Pending", sw: r("Inasubiri") },
  "status.simulated": { en: "SIMULATED", sw: r("UIGAJI") },
  "status.queued": { en: "{count} queued", sw: r("{count} zinasubiri") },

  // ---------------------------------------------------------------- crisis banner (always visible on intake)
  "crisis.always": {
    en: "If you are in danger or thinking of harming yourself, call 1199 (Kenya Red Cross, free, 24 hours) or 999 / 112 (Police emergency).",
    sw: r(
      "Ikiwa uko hatarini au unafikiria kujidhuru, piga simu 1199 (Msalaba Mwekundu Kenya, bure, saa 24) au 999 / 112 (dharura ya Polisi).",
    ),
    sheng: r(
      "Kama uko kwa hatari ama unafikiria kujidhuru, piga 1199 (Red Cross, ni bure, saa 24) ama 999 / 112 (Polisi).",
    ),
  },
  "crisis.detectedSelfHarm": {
    en: "You are not alone. Free, confidential help is available now: call 1199 (Kenya Red Cross) or 0800 723 253 (Befrienders Kenya). You can keep writing; this message will not stop your complaint.",
    sw: r(
      "Hauko peke yako. Msaada wa bure na wa siri unapatikana sasa: piga 1199 (Msalaba Mwekundu Kenya) au 0800 723 253 (Befrienders Kenya). Unaweza kuendelea kuandika; ujumbe huu hautazuia malalamishi yako.",
    ),
  },
  "crisis.detectedViolence": {
    en: "If anyone is in immediate danger, call 999 or 112 (Police emergency) now. You can keep writing; this message will not stop your complaint.",
    sw: r(
      "Ikiwa mtu yeyote yuko hatarini sasa hivi, piga 999 au 112 (dharura ya Polisi) sasa. Unaweza kuendelea kuandika; ujumbe huu hautazuia malalamishi yako.",
    ),
  },

  // ---------------------------------------------------------------- idle clear
  "idle.warning": {
    en: "This device may be shared. For your privacy, your entries will be cleared in {seconds} seconds because there has been no activity.",
    sw: r(
      "Kifaa hiki kinaweza kutumiwa na wengine. Kwa usiri wako, taarifa ulizoandika zitafutwa baada ya sekunde {seconds} kwa kuwa hakuna shughuli.",
    ),
  },
  "idle.stay": { en: "I am still here", sw: r("Bado nipo") },
  "idle.cleared": {
    en: "Your entries were cleared after 10 minutes without activity.",
    sw: r("Taarifa zako zimefutwa baada ya dakika 10 bila shughuli."),
  },

  // ---------------------------------------------------------------- intake
  "intake.title": { en: "Complain about an advocate", sw: r("Lalamika kuhusu wakili") },
  "intake.subtitle": {
    en: "Advocates Complaints Commission. Filing a complaint is free.",
    sw: r("Tume ya Malalamishi dhidi ya Mawakili. Kuwasilisha malalamishi ni bure."),
  },
  "intake.step1.title": { en: "Before you start", sw: r("Kabla ya kuanza") },
  "intake.step1.free": {
    en: "Filing a complaint with the Commission is free. Nobody should ask you to pay.",
    sw: r("Kuwasilisha malalamishi kwa Tume ni bure. Hakuna anayepaswa kukuomba pesa."),
  },
  "intake.step1.mandate": {
    en: "The Commission handles complaints about advocates (lawyers) and law firms. Complaints about judges, magistrates or court staff go to the Judicial Service Commission.",
    sw: r(
      "Tume inashughulikia malalamishi dhidi ya mawakili na kampuni za uwakili. Malalamishi dhidi ya majaji, mahakimu au wafanyakazi wa mahakama yanapelekwa kwa Tume ya Huduma za Mahakama.",
    ),
  },
  "intake.step1.privacy": {
    en: "Your details are used to handle your complaint, under the Data Protection Act, 2019.",
    sw: r("Taarifa zako zinatumika kushughulikia malalamishi yako, chini ya Sheria ya Ulinzi wa Data, 2019."),
  },
  "intake.step1.signIn": {
    en: "The Commission's server requires a verified eCitizen sign-in to accept a complaint. eCitizen sign-in is not yet connected to this portal, so submission will only work in the demonstration setup.",
    sw: r(
      "Seva ya Tume inahitaji uingie kupitia eCitizen iliyothibitishwa ili kupokea malalamishi. Kuingia kwa eCitizen bado hakujaunganishwa na tovuti hii, kwa hiyo kutuma kutafanya kazi tu katika mpangilio wa majaribio.",
    ),
  },
  "intake.step1.confirm": {
    en: "I have read this and my complaint is about an advocate or a law firm.",
    sw: r("Nimesoma haya na malalamishi yangu ni kuhusu wakili au kampuni ya uwakili."),
  },
  "intake.step1.confirmError": {
    en: "Tick the box to confirm you have read this before continuing.",
    sw: r("Weka alama kwenye kisanduku kuthibitisha umesoma kabla ya kuendelea."),
  },

  "intake.step2.title": { en: "Which advocate is it?", sw: r("Ni wakili gani?") },
  "intake.step2.searchLabel": {
    en: "Advocate's name, law firm, town or building",
    sw: r("Jina la wakili, kampuni ya uwakili, mji au jengo"),
  },
  "intake.step2.searchHint": {
    en: "Type at least 2 letters, for example the advocate's name or the building where their office is.",
    sw: r("Andika angalau herufi 2, kwa mfano jina la wakili au jengo ilipo ofisi yake."),
  },
  "intake.step2.p105Term": { en: "P.105 roll number", sw: r("Nambari ya orodha P.105") },
  "intake.step2.p105Explain": {
    en: "This is the advocate's registration number on the Roll of Advocates. You do not need it to file a complaint.",
    sw: r("Hii ni nambari ya usajili wa wakili kwenye Orodha ya Mawakili. Huhitaji nambari hii ili kuwasilisha malalamishi."),
  },
  "intake.step2.searching": { en: "Searching…", sw: r("Inatafuta…") },
  "intake.step2.results": {
    en: "{count} advocates found",
    sw: r("Mawakili {count} wamepatikana"),
  },
  "intake.step2.oneResult": { en: "1 advocate found", sw: r("Wakili 1 amepatikana") },
  "intake.step2.noResults": {
    en: "No advocates matched. Check the spelling, try the firm or building name, or continue with the name as you typed it.",
    sw: r(
      "Hakuna wakili aliyepatikana. Angalia tahajia, jaribu jina la kampuni au jengo, au endelea na jina kama ulivyoliandika.",
    ),
  },
  "intake.step2.searchFailed": {
    en: "We could not search right now. You can try again, or continue with the name as you typed it.",
    sw: r("Hatukuweza kutafuta sasa hivi. Unaweza kujaribu tena, au kuendelea na jina kama ulivyoliandika."),
  },
  "intake.step2.choose": { en: "Choose {name}", sw: r("Chagua {name}") },
  "intake.step2.useTyped": {
    en: "Continue with \u201c{name}\u201d as typed",
    sw: r("Endelea na \u201c{name}\u201d kama ulivyoandika"),
  },
  "intake.step2.selected": { en: "Selected advocate", sw: r("Wakili uliyemchagua") },
  "intake.step2.chooseError": {
    en: "Choose an advocate from the list, or type a name and continue with it as typed.",
    sw: r("Chagua wakili kwenye orodha, au andika jina na uendelee nalo kama ulivyoliandika."),
  },
  "intake.step2.practising": { en: "LSK status: {status}", sw: r("Hali ya LSK: {status}") },

  "intake.step3.title": { en: "What happened?", sw: r("Nini kilitokea?") },
  "intake.step3.examplesTitle": {
    en: "Examples of what people complain about",
    sw: r("Mifano ya mambo ambayo watu hulalamikia"),
  },
  "intake.step3.example.money": {
    en: "The advocate took my money and stopped answering.",
    sw: r("Wakili alichukua pesa zangu na akanyamaza."),
  },
  "intake.step3.example.account": {
    en: "The advocate will not tell me what happened to money paid for me.",
    sw: r("Wakili hataki kunieleza kilichotokea kwa pesa zilizolipwa kwa ajili yangu."),
  },
  "intake.step3.example.service": {
    en: "The advocate was paid but did not do the work.",
    sw: r("Wakili alilipwa lakini hakufanya kazi."),
  },
  "intake.step3.example.documents": {
    en: "The advocate is keeping my documents, such as a title deed.",
    sw: r("Wakili anashikilia nyaraka zangu, kama hati ya umiliki wa ardhi."),
  },
  "intake.step3.examplesNote": {
    en: "You do not need to choose a category. Describe what happened in your own words; the Commission decides the category.",
    sw: r("Huhitaji kuchagua aina ya kosa. Eleza kilichotokea kwa maneno yako; Tume itaamua aina yake."),
  },
  "intake.step3.county": { en: "Your county", sw: r("Kaunti yako") },
  "intake.step3.countyError": { en: "Choose your county.", sw: r("Chagua kaunti yako.") },
  "intake.step3.countyPlaceholder": { en: "Choose a county", sw: r("Chagua kaunti") },
  "intake.step3.narrative": { en: "Describe what happened", sw: r("Eleza kilichotokea") },
  "intake.step3.narrativeHint": {
    en: "Include dates, amounts paid, and M-Pesa or bank references if you have them.",
    sw: r("Andika tarehe, kiasi ulicholipa, na nambari za M-Pesa au benki kama unazo."),
  },
  "intake.step3.narrativeError": {
    en: "Describe what happened before continuing.",
    sw: r("Eleza kilichotokea kabla ya kuendelea."),
  },
  "intake.step3.readBack": { en: "Read my statement aloud", sw: r("Nisomee maelezo yangu") },
  "intake.step3.readBackUnavailable": {
    en: "Read-aloud needs a voice installed on this device. None is available, so the statement cannot be read aloud here.",
    sw: r("Kusoma kwa sauti kunahitaji sauti iliyowekwa kwenye kifaa hiki. Hakuna inayopatikana, kwa hiyo maelezo hayawezi kusomwa hapa."),
  },
  "intake.step3.readBackStop": { en: "Stop reading", sw: r("Acha kusoma") },

  "intake.step4.title": { en: "Check and send", sw: r("Hakiki na utume") },
  "intake.step4.intro": {
    en: "This is what will be sent to the Commission. Use Edit to change any part.",
    sw: r("Haya ndiyo yatakayotumwa kwa Tume. Tumia Badilisha kubadilisha sehemu yoyote."),
  },
  "intake.step4.advocate": { en: "Advocate", sw: r("Wakili") },
  "intake.step4.county": { en: "County", sw: r("Kaunti") },
  "intake.step4.statement": { en: "Your statement", sw: r("Maelezo yako") },
  "intake.step4.language": { en: "Language of statement", sw: r("Lugha ya maelezo") },
  "intake.step4.advocateNote": {
    en: "Your advocate's name is added to the first line of your statement.",
    sw: r("Fomu ya malalamishi haina sehemu maalum ya wakili, kwa hiyo wakili uliyemchagua ataongezwa kama mstari wa kwanza wa maelezo yako."),
  },
  "intake.step4.respondentLine": { en: "Respondent advocate: {name}", sw: r("Wakili anayelalamikiwa: {name}") },
  "intake.step4.submit": { en: "Send my complaint", sw: r("Tuma malalamishi yangu") },
  "intake.step4.submitting": { en: "Sending…", sw: r("Inatuma…") },

  "intake.error.unauthorized": {
    en: "The server did not accept your sign-in. Sign in again and retry.",
    sw: r("Seva haikukubali kuingia kwako. Ingia tena kisha ujaribu tena."),
  },
  "intake.error.forbidden": {
    en: "The server could not confirm your identity, so the complaint was not received.",
    sw: r("Seva haikuweza kuthibitisha utambulisho wako, kwa hiyo malalamishi hayakupokelewa."),
  },
  "intake.error.limit": {
    en: "You have reached today's limit of complaint forms. Please try again tomorrow or visit a Commission office.",
    sw: r("Umefikia kikomo cha fomu za malalamishi kwa leo. Tafadhali jaribu kesho au tembelea ofisi ya Tume."),
  },
  "intake.error.invalid": {
    en: "The server rejected some details. Check your entries and try again.",
    sw: r("Seva imekataa baadhi ya taarifa. Hakiki ulichoandika kisha ujaribu tena."),
  },
  "intake.error.network": {
    en: "We could not reach the Commission's server. Your entries are still here. Check your connection and try again.",
    sw: r("Hatukuweza kufikia seva ya Tume. Taarifa zako bado zipo. Angalia mtandao kisha ujaribu tena."),
  },
  "intake.error.server": {
    en: "The Commission's server had a problem and did not confirm your complaint. Your entries are still here. Try again shortly.",
    sw: r("Seva ya Tume imepata tatizo na haikuthibitisha malalamishi yako. Taarifa zako bado zipo. Jaribu tena baada ya muda mfupi."),
  },
  "intake.error.noReference": {
    en: "The server replied but did not issue a reference, so we cannot confirm your complaint was received. Try again.",
    sw: r("Seva ilijibu lakini haikutoa nambari ya kumbukumbu, kwa hiyo hatuwezi kuthibitisha malalamishi yamepokelewa. Jaribu tena."),
  },
  "intake.serverEmergency": { en: "Message from the Commission's server", sw: r("Ujumbe kutoka kwa seva ya Tume") },

  "intake.done.title": { en: "Your complaint was registered", sw: r("Malalamishi yako yamesajiliwa") },
  "intake.done.reference": { en: "Case reference (issued by the server)", sw: r("Nambari ya kesi (imetolewa na seva)") },
  "intake.done.receivedAt": { en: "Received", sw: r("Imepokelewa") },
  "intake.done.pending": {
    en: "The Commission is now preparing the formal notice to the advocate. The 14-day response period starts only when that notice is served, so no deadline is shown yet.",
    sw: r("Tume sasa inaandaa notisi rasmi kwa wakili. Muda wa siku 14 wa kujibu unaanza tu notisi hiyo ikishawasilishwa, kwa hiyo hakuna tarehe ya mwisho inayoonyeshwa bado."),
  },
  "intake.done.crisisStored": {
    en: "Your complaint was saved and a Commission officer has been asked to contact you. If you are in danger, call for help now.",
    sw: r("Malalamishi yako yamehifadhiwa na afisa wa Tume ameombwa kuwasiliana nawe. Ukiwa hatarini, piga simu kupata msaada sasa."),
  },
  "intake.done.next": {
    en: "What happens next: Commission staff review your complaint and contact you using the reference above.",
    sw: r("Kinachofuata: Wafanyakazi wa Tume hupitia malalamishi yako na kuwasiliana nawe kwa kutumia nambari iliyo juu."),
  },
  "intake.done.track": {
    en: "How to track it: keep your case reference. Quote it when you call or visit a Commission office.",
    sw: r("Jinsi ya kufuatilia: hifadhi nambari yako ya kesi. Itaje unapopiga simu au kutembelea ofisi ya Tume."),
  },
  "intake.done.evidence": {
    en: "Add evidence (optional)",
    sw: r("Ongeza ushahidi (si lazima)"),
  },
  "intake.done.newComplaint": { en: "Start a new complaint", sw: r("Anza malalamishi mapya") },

  // ---------------------------------------------------------------- voice recorder
  "voice.title": { en: "Record yourself (optional)", sw: r("Jirekodi (si lazima)") },
  "voice.explain": {
    en: "You can record your statement and listen back before typing it. The recording stays on this device and is not sent anywhere. Please type your statement in the box.",
    sw: r(
      "Unaweza kurekodi maelezo yako ili kuyasikiliza kabla ya kuyaandika. Kubadilisha sauti kuwa maandishi bado hakujaunganishwa na tovuti hii, na rekodi haitumwi popote. Tafadhali andika maelezo yako kwenye kisanduku.",
    ),
  },
  "voice.start": { en: "Start recording", sw: r("Anza kurekodi") },
  "voice.stop": { en: "Stop recording ({seconds} s)", sw: r("Acha kurekodi (sekunde {seconds})") },
  "voice.recording": { en: "Recording…", sw: r("Inarekodi…") },
  "voice.delete": { en: "Delete recording", sw: r("Futa rekodi") },
  "voice.playback": { en: "Your recording", sw: r("Rekodi yako") },
  "voice.micError": {
    en: "The microphone could not be used. Check the browser permission, or type your statement instead.",
    sw: r("Maikrofoni haikuweza kutumika. Angalia ruhusa ya kivinjari, au andika maelezo yako badala yake."),
  },
  "voice.unsupported": {
    en: "This browser cannot record audio. Please type your statement.",
    sw: r("Kivinjari hiki hakiwezi kurekodi sauti. Tafadhali andika maelezo yako."),
  },

  // ---------------------------------------------------------------- KSL guide
  "ksl.open": { en: "Kenyan Sign Language help", sw: r("Msaada wa Lugha ya Ishara ya Kenya") },
  "ksl.close": { en: "Close sign language help", sw: r("Funga msaada wa lugha ya ishara") },
  "ksl.title": { en: "Kenyan Sign Language (KSL) help", sw: r("Msaada wa Lugha ya Ishara ya Kenya") },
  "ksl.videoPending": {
    en: "A KSL video for this step is not available yet.",
    sw: r("Video ya Lugha ya Ishara kwa hatua hii bado haipatikani."),
  },
  "ksl.interpreter": {
    en: "To file with a KSL interpreter, visit a Commission counter. A live video interpreter is not yet connected to this portal.",
    sw: r("Ili kuwasilisha kwa msaada wa mkalimani wa Lugha ya Ishara, tembelea kaunta ya Tume. Mkalimani wa video bado hajaunganishwa na tovuti hii."),
  },
  "ksl.step1": {
    en: "Read the notice. Tick the box to confirm your complaint is about an advocate.",
    sw: r("Soma tangazo. Weka alama kwenye kisanduku kuthibitisha malalamishi yako ni kuhusu wakili."),
  },
  "ksl.step2": {
    en: "Type the advocate's name, firm or building. Choose from the list, or continue with what you typed.",
    sw: r("Andika jina la wakili, kampuni au jengo. Chagua kwenye orodha, au endelea na ulichoandika."),
  },
  "ksl.step3": {
    en: "Choose your county and describe what happened in your own words.",
    sw: r("Chagua kaunti yako na ueleze kilichotokea kwa maneno yako."),
  },
  "ksl.step4": {
    en: "Check everything, then send. Keep the Help Form ID you receive.",
    sw: r("Hakiki kila kitu, kisha utume. Hifadhi Nambari ya Fomu utakayopokea."),
  },

  // ---------------------------------------------------------------- evidence stitcher
  "evidence.title": { en: "Add photos or PDFs as evidence", sw: r("Ongeza picha au PDF kama ushahidi") },
  "evidence.explain": {
    en: "Take photos of receipts or choose files. Photos are resized and saved as one PDF before sending, so the sealed file is the resized version. Location and camera data in photos are removed.",
    sw: r("Piga picha za stakabadhi au chagua faili. Picha hupunguzwa ukubwa na kuhifadhiwa kama PDF moja kabla ya kutumwa, kwa hiyo faili inayofungwa ni ile iliyopunguzwa. Taarifa za mahali na kamera kwenye picha huondolewa."),
  },
  "evidence.camera": { en: "Take a photo", sw: r("Piga picha") },
  "evidence.choose": { en: "Choose files", sw: r("Chagua faili") },
  "evidence.limit": {
    en: "Maximum size after combining: {size}. The server accepts up to 1 MiB per request.",
    sw: r("Ukubwa wa juu baada ya kuunganisha: {size}. Seva inapokea hadi MiB 1 kwa kila ombi."),
  },
  "evidence.page": { en: "Page {n}: {name}", sw: r("Ukurasa {n}: {name}") },
  "evidence.moveUp": { en: "Move page {n} up", sw: r("Sogeza ukurasa {n} juu") },
  "evidence.moveDown": { en: "Move page {n} down", sw: r("Sogeza ukurasa {n} chini") },
  "evidence.remove": { en: "Remove page {n}", sw: r("Ondoa ukurasa {n}") },
  "evidence.seal": { en: "Combine and send for sealing", sw: r("Unganisha na utume kwa kufungwa") },
  "evidence.sealing": { en: "Combining and sending…", sw: r("Inaunganisha na kutuma…") },
  "evidence.tooLarge": {
    en: "The combined file is {size}, which is over the {limit} limit. Remove a page or use fewer photos.",
    sw: r("Faili iliyounganishwa ni {size}, zaidi ya kikomo cha {limit}. Ondoa ukurasa au tumia picha chache."),
  },
  "evidence.unsupportedFile": {
    en: "{name} is not a photo or PDF, so it was not added.",
    sw: r("{name} si picha wala PDF, kwa hiyo haikuongezwa."),
  },
  "evidence.readFailed": {
    en: "{name} could not be read. Try taking the photo again.",
    sw: r("{name} haikuweza kusomwa. Jaribu kupiga picha tena."),
  },
  "evidence.noToken": {
    en: "Attaching documents needs a signed-in session. You can also bring them to a Commission counter.",
    sw: r("Kutuma ushahidi kunahitaji kuingia, jambo ambalo bado halijaunganishwa na tovuti hii."),
  },
  "evidence.failed": {
    en: "The evidence was not sealed ({detail}). Your pages are still here; try again.",
    sw: r("Ushahidi haukufungwa ({detail}). Kurasa zako bado zipo; jaribu tena."),
  },
  "evidence.sealed": { en: "Evidence sealed by the server", sw: r("Ushahidi umefungwa na seva") },
  "evidence.evidenceId": { en: "Evidence ID", sw: r("Nambari ya ushahidi") },
  "evidence.digest": { en: "SHA-256 digest", sw: r("Muhtasari wa SHA-256") },
  "evidence.sealedAt": { en: "Sealed at", sw: r("Ilifungwa saa") },
  "evidence.certificate": {
    en: "Section 106B certificate reference",
    sw: r("Kumbukumbu ya cheti cha Kifungu 106B"),
  },

  // ---------------------------------------------------------------- verify
  "verify.title": { en: "Check a Certificate of Good Standing", sw: r("Hakiki Cheti cha Hadhi Njema") },
  "verify.subtitle": {
    en: "Enter the code from the certificate's QR code, or open the link printed on it.",
    sw: r("Weka msimbo kutoka kwa QR ya cheti, au fungua kiungo kilichochapishwa juu yake."),
  },
  "verify.tokenLabel": {
    en: "Certificate serial (e.g. COGS-2026-00097) or QR code",
    sw: r("Nambari ya cheti (mfano COGS-2026-00097) au msimbo wa QR"),
  },
  "verify.tokenError": {
    en: "Enter the certificate serial or its QR code.",
    sw: r("Weka nambari ya cheti au msimbo wake wa QR."),
  },
  "verify.check": { en: "Check certificate", sw: r("Hakiki cheti") },
  "verify.checking": { en: "Checking…", sw: r("Inahakiki…") },
  "verify.state.validDefault": {
    en: "Valid Certificate of Good Standing",
    sw: r("Cheti Halali cha Hadhi Njema"),
  },
  "verify.state.expired": { en: "Certificate expired", sw: r("Muda wa cheti umekwisha") },
  "verify.state.sanctioned": { en: "Sanctioned or revoked", sw: r("Ameadhibiwa au cheti kimefutwa") },
  "verify.state.invalid": { en: "Not a valid certificate", sw: r("Si cheti halali") },
  "verify.state.notFound": { en: "Certificate not found", sw: r("Cheti hakikupatikana") },
  "verify.state.unknown": { en: "Could not check right now", sw: r("Haikuweza kuhakikiwa sasa") },
  "verify.unknownExplain": {
    en: "We could not confirm this certificate. Try again, or contact the Commission.",
    sw: r("Hatukuweza kuthibitisha cheti hiki. Jaribu tena, au wasiliana na Tume."),
  },
  "verify.notFoundExplain": {
    en: "The Commission's server has no certificate for this code. Check the code, or contact the Commission.",
    sw: r("Seva ya Tume haina cheti cha msimbo huu. Hakiki msimbo, au wasiliana na Tume."),
  },
  "verify.name": { en: "Advocate", sw: r("Wakili") },
  "verify.roll": { en: "P.105 roll number", sw: r("Nambari ya orodha P.105") },
  "verify.serial": { en: "Certificate serial", sw: r("Nambari ya cheti") },
  "verify.expires": { en: "Expires", sw: r("Muda unaisha") },
  "verify.checkedAt": { en: "Checked at {time} EAT", sw: r("Imehakikiwa saa {time} EAT") },
  "verify.checkedAtUnavailable": {
    en: "Time of check unavailable",
    sw: r("Muda wa uhakiki haupatikani"),
  },
  "verify.serverStatus": { en: "Commission's statement", sw: r("Taarifa ya Tume") },
  "verify.demoBanner": {
    en: "DEMO DATA: this certificate is synthetic test data, not a real advocate.",
    sw: r("DATA YA MAJARIBIO: cheti hiki ni data bandia ya majaribio, si wakili halisi."),
  },
  "verify.sig.title": { en: "Signature checks", sw: r("Uhakiki wa sahihi") },
  "verify.sig.ed25519": { en: "Classical signature (Ed25519)", sw: r("Sahihi ya kawaida (Ed25519)") },
  "verify.sig.mldsa65": { en: "Post-quantum signature (ML-DSA-65)", sw: r("Sahihi ya baada ya quantum (ML-DSA-65)") },
  "verify.sig.verified": { en: "Verified", sw: r("Imethibitishwa") },
  "verify.sig.failed": { en: "Failed", sw: r("Imeshindwa") },
  "verify.sig.unknown": {
    en: "Could not be checked",
    sw: r("Haikuweza kuhakikiwa"),
  },
  "verify.sig.not_checked": {
    en: "Not checked (the register has no signature on file)",
    sw: r("Haijahakikiwa (rejista haina sahihi iliyohifadhiwa)"),
  },
  "verify.shareTitle": { en: "Link to this check", sw: r("Kiungo cha uhakiki huu") },

  // ---------------------------------------------------------------- staff: layout + hub
  "app.name": { en: "ACCMIS" },
  "app.org": { en: "Advocates Complaints Commission · Office of the Attorney General, Republic of Kenya" },
  "app.skip": { en: "Skip to main content" },
  "app.nav": { en: "Portals" },
  "nav.intake": { en: "File a complaint" },
  "nav.verify": { en: "Check a certificate" },
  "nav.triage": { en: "Counter triage" },
  "nav.reply": { en: "Advocate reply" },
  "nav.cases": { en: "Counsel workbench" },
  "nav.kpis": { en: "Scorecard" },

  // ---------------------------------------------------------------- public shell
  "shell.nav": { en: "Public services", sw: r("Huduma za umma") },
  "shell.menu": { en: "Menu", sw: r("Menyu") },
  "shell.file": { en: "File a complaint", sw: r("Wasilisha malalamiko") },
  "shell.verify": { en: "Verify a certificate", sw: r("Hakiki cheti") },
  "shell.scorecard": { en: "Quarterly scorecard", sw: r("Alama za robo mwaka") },
  "shell.help": {
    en: "Need urgent help? Call 1199 (free, 24/7) or 999.",
    sw: r("Unahitaji msaada wa dharura? Piga 1199 (bila malipo, saa 24) au 999."),
  },
  "shell.demo": {
    en: "Demonstration environment with synthetic data. Do not enter real personal information.",
    sw: r("Mazingira ya maonyesho yenye data ya kubuni. Usiweke taarifa yoyote ya kibinafsi ya kweli."),
  },
  "shell.demoSession": {
    en: "Demonstration session. All records are synthetic; do not enter real personal data.",
    sw: r("Kipindi cha maonyesho. Kumbukumbu zote ni za kubuni; usiweke taarifa halisi za kibinafsi."),
  },
  "shell.staffSignIn": { en: "Staff and advocates: sign in", sw: r("Watendaji na mawakili: ingia") },

  // ---------------------------------------------------------------- workstation shell
  "shell.workstation": { en: "Workstation", sw: r("Eneo la kazi") },
  "shell.signIn": { en: "Sign in", sw: r("Ingia") },
  "shell.signOut": { en: "Sign out", sw: r("Toka") },
  "shell.signOutFailed": {
    en: "Sign-out did not complete. Try again.",
    sw: r("Kutoka hakukamilika. Jaribu tena."),
  },
  "shell.signedIn": { en: "Signed in as {role}", sw: r("Umeingia kama {role}") },
  "shell.noSession": { en: "No staff session", sw: r("Hakuna kipindi cha mtendaji") },
  "shell.demoTools": { en: "Demonstration tools", sw: r("Zana za maonyesho") },
  "shell.demoToolsNote": {
    en: "Demo only: these controls do not send requests to the Commission's systems.",
    sw: r("Maonyesho pekee: vidhibiti hivi havitumi maombi kwenye mifumo ya Tume."),
  },
  "shell.role.citizen": { en: "Citizen", sw: r("Mwananchi") },
  "shell.role.clerk": { en: "Counter clerk", sw: r("Karani wa kaunta") },
  "shell.role.counsel": { en: "State Counsel", sw: r("Wakili wa Serikali") },
  "shell.role.prosecutor": { en: "Prosecutor", sw: r("Mwendesha mashtaka") },
  "shell.role.mediator": { en: "Mediator", sw: r("Mpatanishi") },
  "shell.role.supervisor": { en: "Supervisor", sw: r("Msimamizi") },
  "shell.role.commissioner": { en: "Commissioner", sw: r("Kamishna") },
  "shell.role.auditor": { en: "Auditor", sw: r("Mkaguzi") },
  "shell.role.admin": { en: "Administrator", sw: r("Msimamizi wa mfumo") },
  "shell.role.advocate": { en: "Advocate", sw: r("Wakili") },

  // ---------------------------------------------------------------- civic gateway
  "gateway.org": {
    en: "Office of the Attorney General · Advocates Complaints Commission",
    sw: r("Ofisi ya Mwanasheria Mkuu wa Serikali · Tume ya Malalamiko ya Mawakili"),
  },
  "gateway.lead": {
    en: "The Commission handles complaints about the professional conduct of advocates in Kenya. Filing is free.",
    sw: r("Tume hushughulikia malalamiko kuhusu mwenendo wa kitaaluma wa mawakili nchini Kenya. Kuwasilisha ni bure."),
  },
  "gateway.file.title": {
    en: "File a complaint against an advocate",
    sw: r("Wasilisha malalamiko dhidi ya wakili"),
  },
  "gateway.file.body": {
    en: "Tell us what happened, step by step. You can file in English, Kiswahili or Sheng.",
    sw: r("Tuambie kilichotokea, hatua kwa hatua. Unaweza kuwasilisha kwa Kiingereza, Kiswahili au Sheng."),
  },
  "gateway.file.action": { en: "Start a complaint", sw: r("Anza malalamiko") },
  "gateway.verify.title": {
    en: "Verify a Certificate of Good Standing",
    sw: r("Hakiki Cheti cha Hali Nzuri ya Utendaji"),
  },
  "gateway.verify.body": {
    en: "Check whether an advocate's certificate is current, expired or withdrawn.",
    sw: r("Angalia kama cheti cha wakili ni cha sasa, kimeisha muda au kimeondolewa."),
  },
  "gateway.verify.action": { en: "Check a certificate", sw: r("Hakiki cheti") },
  "gateway.scorecard.title": { en: "Quarterly scorecard", sw: r("Alama za robo mwaka") },
  "gateway.scorecard.body": {
    en: "How many complaints, certificates and settlements the Commission handled this quarter.",
    sw: r("Malalamiko, vyeti na mapatano yaliyoshughulikiwa na Tume katika robo mwaka huu."),
  },
  "gateway.scorecard.action": { en: "See the figures", sw: r("Ona takwimu") },
  "gateway.jsc": {
    en: "This service handles complaints about advocates. Complaints about judges or court staff go to the Judicial Service Commission.",
    sw: r("Huduma hii hushughulikia malalamiko kuhusu mawakili. Malalamiko kuhusu majaji au watumishi wa mahakama hupelekwa kwa Tume ya Utumishi wa Mahakama."),
  },

  // ---------------------------------------------------------------- sign-in
  "signin.title": { en: "Staff and advocate sign-in", sw: r("Kuingia kwa watendaji na mawakili") },
  "signin.unavailable": {
    en: "Staff and advocate sign-in is not available yet. Please use a Commission counter or contact the Commission for access.",
    sw: r("Kuingia kwa watendaji na mawakili bado hakupatikani. Tafadhali tumia kaunta ya Tume au wasiliana na Tume kupata ufikiaji."),
  },
  "signin.bff": { en: "Continue to sign in", sw: r("Endelea kuingia") },
  "signin.demoLead": {
    en: "Demonstration sign-in. Choose a role and enter the shared demonstration passphrase. Every identity here is synthetic.",
    sw: r("Kuingia kwa maonyesho. Chagua jukumu na uweke neno la siri la maonyesho. Watambulisho wote hapa ni wa kubuni."),
  },
  "signin.passphrase": { en: "Demonstration passphrase", sw: r("Neno la siri la maonyesho") },
  "signin.demoNote": {
    en: "All records in this environment are synthetic. Do not enter real personal data.",
    sw: r("Kumbukumbu zote katika mazingira haya ni za kubuni. Usiweke taarifa halisi za kibinafsi."),
  },
  "signin.signInAs": { en: "Sign in as {role}", sw: r("Ingia kama {role}") },
  "signin.working": { en: "Signing in…", sw: r("Inaingia…") },
  "signin.error.passphrase": { en: "That passphrase was not accepted.", sw: r("Neno la siri halikukubaliwa.") },
  "signin.error.rate": {
    en: "Too many attempts. Wait a few minutes and try again.",
    sw: r("Majaribio mengi mno. Subiri dakika chache kisha ujaribu tena."),
  },
  "signin.error.unavailable": {
    en: "Demonstration sign-in is unavailable right now.",
    sw: r("Kuingia kwa maonyesho hakupatikani sasa hivi."),
  },
  "signin.error.generic": { en: "Sign-in did not complete. Try again.", sw: r("Kuingia hakukamilika. Jaribu tena.") },
  "signin.clerk": { en: "Counter clerk", sw: r("Karani wa kaunta") },
  "signin.clerk.body": { en: "Log walk-in complaints at the counter.", sw: r("Andika malalamiko ya wateja kaunta.") },
  "signin.advocate": { en: "Advocate", sw: r("Wakili") },
  "signin.advocate.body": { en: "Answer a complaint count by count.", sw: r("Jibu malalamiko kipengele kwa kipengele.") },
  "signin.counsel": { en: "State Counsel", sw: r("Wakili wa Serikali") },
  "signin.counsel.body": { en: "Review evidence and record decisions.", sw: r("Kagua ushahidi na uandike maamuzi.") },
  "signin.mediator": { en: "Mediator", sw: r("Mpatanishi") },
  "signin.mediator.body": { en: "Open the confidential mediation room.", sw: r("Fungua chumba cha upatanishi cha siri.") },
  "signin.supervisor": { en: "Supervisor", sw: r("Msimamizi") },
  "signin.supervisor.body": { en: "Review and approve decisions.", sw: r("Kagua na uidhinishe maamuzi.") },
  "signin.go": { en: "Open", sw: r("Fungua") },

  // ---------------------------------------------------------------- workstation gate
  "workstation.unavailable.title": { en: "Sign-in is not available yet", sw: r("Kuingia bado hakupatikani") },
  "workstation.unavailable.body": {
    en: "Staff and advocate services open here once Commission sign-in is connected. Until then, please use a Commission counter.",
    sw: r("Huduma za watendaji na mawakili zitafunguliwa hapa mara kuingia kwa Tume kuunganishwa. Hadi wakati huo, tafadhali tumia kaunta ya Tume."),
  },
  "workstation.denied.title": { en: "This page is not open to your role", sw: r("Ukurasa huu haujafunguliwa kwa jukumu lako") },
  "workstation.denied.body": {
    en: "Your session role ({role}) cannot open this workstation. If you believe this is wrong, contact the Commission's system administrator.",
    sw: r("Jukumu la kipindi chako ({role}) haliwezi kufungua eneo hili la kazi. Ikiwa unaona hii si sahihi, wasiliana na msimamizi wa mfumo wa Tume."),
  },

  // ---------------------------------------------------------------- demo token bar
  "token.title": { en: "Staff session (demo)" },
  "token.explain": {
    en: "Commission sign-in is not available yet. Paste an access token to use the Commission's systems. It is kept in memory only and cleared when the page closes or the token expires.",
  },
  "token.label": { en: "Access token" },
  "token.use": { en: "Use token" },
  "token.clear": { en: "Clear token" },
  "token.none": { en: "No staff token" },
  "token.active": { en: "Token active · role {role} · MFA (acr) {acr} · expires {expires}" },
  "token.malformed": { en: "That is not a readable JWT access token." },
  "token.expired": { en: "That token has already expired." },
  "token.unverified": {
    en: "Claims are shown as read from the token. Only the server verifies its signature.",
  },

  // ---------------------------------------------------------------- dynamic island
  "sync.now": { en: "Sync now" },
  "sync.syncing": { en: "Syncing…" },
  "sync.result": { en: "Synced {synced}, still queued {left}" },
  "sync.blocked": { en: "Another tab is already syncing." },

  // ---------------------------------------------------------------- triage
  "triage.title": { en: "Walk-in counter" },
  "triage.subtitle": {
    en: "Log a walk-in complaint. Press Enter in any field to register. Shift+Enter adds a new line in the summary.",
  },
  "triage.office": { en: "Regional office" },
  "triage.officeNote": { en: "Remembered on this terminal (not personal data)." },
  "triage.county": { en: "Complainant's county" },
  "triage.countyPlaceholder": { en: "Choose a county" },
  "triage.language": { en: "Language of summary" },
  "triage.narrative": { en: "Complaint summary" },
  "triage.narrativeHint": {
    en: "Include the advocate's name or firm at the start of your statement.",
  },
  "triage.submit": { en: "Register walk-in (Enter)" },
  "triage.saving": { en: "Saving…" },
  "triage.errors.county": { en: "Choose the complainant's county." },
  "triage.errors.narrative": { en: "Enter a complaint summary." },
  "triage.lastTitle": { en: "Last registered" },
  "triage.lastServer": { en: "Help Form ID {id} · registered {time} EAT" },
  "triage.lastQueued": { en: "Saved on this terminal at {time} EAT; will sync when internet returns." },
  "triage.flag": { en: "Flag for correction" },
  "triage.flagged": {
    en: "Flagged on this screen only. Record the correction in the paper register.",
  },
  "triage.savedOffline": { en: "Saved on this terminal; will sync when internet returns." },
  "triage.saveFailed": {
    en: "Not saved. This terminal could not store the record ({detail}). Keep the paper form and try again.",
  },
  "triage.serverRejected": { en: "The server rejected the record: {detail}. It was not queued." },
  "triage.crisis": {
    en: "Registered and flagged for the Senior Duty Officer: the statement mentions a risk of harm. Give the complainant the helpline now (Kenya Red Cross {helpline}; emergency {emergency}). Server message: {message}",
  },
  "triage.sticker": { en: "Folder sticker" },
  "triage.stickerPending": { en: "PENDING: not an official number" },
  "triage.stickerServer": { en: "Case reference, issued by the Commission's server." },
  "triage.printSticker": { en: "Print sticker" },
  "triage.reprintAfterSync": {
    en: "After it syncs, reprint the sticker with the server-issued Help Form ID.",
  },

  // ---------------------------------------------------------------- advocate reply
  "reply.title": { en: "Respond to a complaint" },
  "reply.subtitle": { en: "Answer each count separately. Your replies are kept on this page only until sent." },
  "reply.complaintId": { en: "Complaint ID (UUID from your Section 53 notice)" },
  "reply.clockTitle": { en: "Section 53 response deadline" },
  "reply.clockUnavailable": {
    en: "Deadline unavailable: contact the Commission.",
  },
  "reply.clockRemaining": { en: "{days} days {hours} hours remaining · due {due} EAT" },
  "reply.clockOverdue": { en: "Past due since {due} EAT" },
  "reply.consequence": {
    en: "Consequence text not available: it must come from the server or a counsel-approved notice (pending legal review).",
  },
  "reply.countsTitle": { en: "Count-by-count reply" },
  "reply.countsNote": {
    en: "Enter the allegation number shown on your notice for each count.",
  },
  "reply.count": { en: "Count {n}" },
  "reply.allegationId": { en: "Allegation ID" },
  "reply.posture": { en: "Your position" },
  "reply.posture.ADMIT_AND_PROPOSE_SETTLEMENT": { en: "Admit and propose a settlement" },
  "reply.posture.DENY_WITH_SUBSTANTIVE_DEFENCE": { en: "Deny, with a substantive defence" },
  "reply.posture.PLEAD_FEE_DISPUTE_TAXATION": { en: "Fee dispute: ask for taxation" },
  "reply.posture.PRELIMINARY_OBJECTION": { en: "Raise a preliminary objection" },
  "reply.countResult.ok": { en: "Count {n}: accepted by the server" },
  "reply.countResult.failed": { en: "Count {n}: not sent ({detail})" },
  "reply.text": { en: "Your explanation" },
  "reply.exhibits": { en: "Exhibit evidence IDs (comma separated, optional)" },
  "reply.addCount": { en: "Add another count" },
  "reply.removeCount": { en: "Remove count {n}" },
  "reply.submit": { en: "Send reply" },
  "reply.sending": { en: "Sending…" },
  "reply.sent": { en: "The server accepted the reply for {count} counts." },
  "reply.failed": { en: "The reply was not sent: {detail}. Your text is still here." },
  "reply.notServed": {
    en: "Online replies are not open yet. Your text is still here; send your reply in writing to the Commission.",
  },
  "reply.errors.complaintId": { en: "Enter the complaint ID as a UUID." },
  "reply.errors.allegation": { en: "Count {n}: enter the allegation ID." },
  "reply.errors.text": { en: "Count {n}: write your explanation." },
  "reply.unsaved": { en: "You have unsent reply text. Leave anyway?" },
  "plan.title": { en: "Repayment proposal preview" },
  "plan.total": { en: "Amount to repay (KES)" },
  "plan.totalHint": { en: "Whole shillings and cents, for example 450000.00" },
  "plan.totalError": { en: "Enter an amount above zero with at most 2 decimal places." },
  "plan.months": { en: "Number of monthly installments (1 to 12)" },
  "plan.installment": { en: "Installment {n}" },
  "plan.remainder": { en: "The final installment absorbs any remainder cents." },
  "plan.sum": { en: "Installments add up to {sum}, exactly the total {total}." },
  "plan.proposal": {
    en: "This schedule is only a proposal. It needs the complainant's and the Commission's approval, and the server's schedule is authoritative.",
  },

  // ---------------------------------------------------------------- workbench
  "cases.title": { en: "Counsel workbench" },
  "cases.subtitle": { en: "Load a complaint to review its evidence and record your decision." },
  "cases.complaintId": { en: "Complaint ID (UUID)" },
  "cases.wormKey": { en: "Evidence key (seaweed_worm_key from the seal receipt)" },
  "cases.load": { en: "Load evidence" },
  "cases.errors.complaintId": { en: "Enter the complaint ID as a UUID." },
  "cases.errors.wormKey": { en: "Enter the evidence key." },
  "cases.room.case": { en: "Case file" },
  "cases.room.enter": { en: "Enter Without Prejudice room" },
  "cases.room.leave": { en: "Return to case file" },
  "cases.room.announceEnter": { en: "Entered the Without Prejudice mediation room." },
  "cases.room.announceLeave": { en: "Returned to the case file." },
  "cases.room.unsaved": { en: "You have unsaved text in this room. Switch anyway? The text will be kept but not saved." },
  "cases.room.backendNote": {
    en: "Not visible to Tribunal prosecutors: enforced by the database row-level security policy on mediation notes (MEDIATOR and AUDITOR roles only).",
  },
  "cases.caseNote": { en: "Case note" },
  "cases.saveCaseNote": { en: "Save case note" },
  "cases.caseNoteUnavailable": { en: "Saving case notes is not available yet. Keep a copy until the case file is updated." },
  "cases.mediationNote": { en: "Mediation note" },
  "cases.saveMediation": { en: "Save to mediation room" },
  "cases.mediationUnavailable": {
    en: "Saving is not available yet: mediation notes must be encrypted, and that service is not available here.",
  },
  "cases.supervisor.title": { en: "Supervisor approval (maker-checker)" },
  "cases.supervisor.recommendation": { en: "Recommendation ID" },
  "cases.supervisor.decision": { en: "Decision" },
  "cases.supervisor.approve": { en: "Approve" },
  "cases.supervisor.reject": { en: "Return without approval" },
  "cases.supervisor.notes": { en: "Review notes" },
  "cases.supervisor.send": { en: "Send decision" },
  "cases.supervisor.sending": { en: "Sending…" },
  "cases.supervisor.mfaOk": { en: "Token MFA assertion: acr = \u201cmfa\u201d" },
  "cases.supervisor.mfaMissing": {
    en: "Approval needs a second security step (MFA). This session does not have one, so the Commission's system will refuse the approval.",
  },
  "cases.supervisor.roleMissing": {
    en: "The token's role is \u201c{role}\u201d. Only SUPERVISOR or COMMISSIONER can approve; the server will refuse.",
  },
  "cases.supervisor.result": { en: "Server dispatched {dispatched}, failed {failed}." },
  "cases.supervisor.itemOk": { en: "Accepted by the workflow engine" },
  "cases.supervisor.itemFailed": { en: "Failed: {error}" },
  "cases.supervisor.errors.recommendation": { en: "Enter the recommendation ID." },
  "cases.supervisor.failed": { en: "Not sent: {detail}" },

  // ---------------------------------------------------------------- DLP viewer
  "dlp.title": { en: "Evidence viewer (no download)" },
  "dlp.deterrent": {
    en: "Save, print and copy shortcuts are blocked inside this viewer as a deterrent only. Every tile carries the server's watermark.",
  },
  "dlp.page": { en: "Page {page} of {total}" },
  "dlp.tile": { en: "Tile column {x}, row {y} of {cols} × {rows}" },
  "dlp.prevPage": { en: "Previous page" },
  "dlp.nextPage": { en: "Next page" },
  "dlp.left": { en: "Pan left" },
  "dlp.right": { en: "Pan right" },
  "dlp.up": { en: "Pan up" },
  "dlp.down": { en: "Pan down" },
  "dlp.keyboard": { en: "Arrow keys pan; Page Up and Page Down change page." },
  "dlp.loading": { en: "Loading watermarked tile…" },
  "dlp.tileAlt": { en: "Watermarked evidence, page {page}, tile {x},{y}" },
  "dlp.watermark": { en: "{who} · {time} EAT · OAG/ACC" },
  "dlp.error.401": { en: "Sign-in required: add a staff token, or it has expired." },
  "dlp.error.COI": { en: "Sign the conflict-of-interest declaration before viewing evidence." },
  "dlp.error.MFA": { en: "This file is behind an ethical wall: an MFA step-up token is required." },
  "dlp.error.WALL": { en: "You are not on the panel assigned to this restricted file." },
  "dlp.error.403": { en: "Access refused by the server." },
  "dlp.error.404": { en: "Complaint not found." },
  "dlp.error.unavailable": { en: "The evidence vault is unavailable. Try again shortly." },
  "dlp.error.other": { en: "The tile could not be loaded ({detail})." },

  // ---------------------------------------------------------------- simulator
  "sim.open": { en: "Agency simulator" },
  "sim.title": { en: "External agency simulator" },
  "sim.explain": {
    en: "SIMULATED. Nothing here calls an agency or the Commission's systems; events are shown on this screen only.",
  },
  "sim.trigger": { en: "Simulate event" },
  "sim.logged": { en: "Simulated {event} at {time} EAT. No request was sent." },
  "sim.event.dt": { en: "Tribunal suspension order (LSK / Disciplinary Tribunal)" },
  "sim.event.stay": { en: "High Court section 62 stay order (Judiciary)" },
  "sim.event.waiver": { en: "Fee waiver voucher (eCitizen)" },

  // ---------------------------------------------------------------- KPIs
  "kpis.title": { en: "Quarterly scorecard" },
  "kpis.subtitle": { en: "Aggregate figures only. No personal data." },
  "kpis.live": { en: "Live from the Commission's scorecard service" },
  "kpis.demo": { en: "Demonstration data", sw: r("Data ya majaribio") },
  "kpis.cached": { en: "Cached snapshot, not live · {period}" },
  "kpis.cachedReason": {
    en: "The Commission's scorecard service could not be reached, so this snapshot may be older than the current quarter.",
  },
  "kpis.count": { en: "{count} indicators shown, as returned by the scorecard service." },
  "kpis.tableCaption": { en: "All quarterly indicators returned by the scorecard service", sw: r("Viashiria vyote vya robo mwaka vilivyorudishwa na huduma ya alama") },
  "kpis.columnIndicator": { en: "Indicator", sw: r("Kiashiria") },
  "kpis.columnValue": { en: "Value", sw: r("Thamani") },
  "kpis.asOf": { en: "Figures as of {time} EAT" },
  "kpis.counties.title": { en: "Complaints by county" },
  "kpis.counties.note": {
    en: "To protect privacy, any county with fewer than 5 complaints is hidden ({count} hidden in this view).",
  },
  "kpis.counties.caption": { en: "Complaints by county, with small counts hidden for privacy" },
  "kpis.counties.county": { en: "County" },
  "kpis.counties.complaints": { en: "Complaints" },
  "kpis.counties.hidden": { en: "Fewer than 5 (hidden)" },
  "kpi.active_running_files": { en: "Active running files" },
  "kpi.walkin_counter_logs": { en: "Walk-in counter logs" },
  "kpi.total_registered_complaints": { en: "Registered complaints" },
  "kpi.cogs_requests_received": { en: "Certificates of Good Standing requested" },
  "kpi.cogs_approved_count": { en: "Certificates approved" },
  "kpi.cogs_denied_count": { en: "Certificates denied" },
  "kpi.ihadr_referred_count": { en: "Referred to mediation (IHADR)" },
  "kpi.ihadr_settled_count": { en: "Settled in mediation" },
  "kpi.ihadr_escalated_count": { en: "Escalated from mediation" },
  "kpi.total_recovered_kes": { en: "Restitution recovered" },
  "kpi.dt_filings_count": { en: "Disciplinary Tribunal filings" },
  "kpi.dt_total_dispositions": { en: "Tribunal dispositions" },
  "kpi.active_suspensions_count": { en: "Active suspensions" },
  "kpi.active_strikeoffs_count": { en: "Active strike-offs" },
  "kpi.outreach_events_count": { en: "Outreach events" },
  "kpi.outreach_students_reached": { en: "Students reached by outreach" },

  // ---------------------------------------------------------------- public tracker & receipt code
  "shell.track": { en: "Track a complaint", sw: r("Fuatilia malalamiko") },
  "gateway.track.title": { en: "Track a complaint", sw: r("Fuatilia malalamiko") },
  "gateway.track.body": {
    en: "Check the current stage of a complaint using your reference number and tracking code.",
    sw: r("Angalia hatua ya sasa ya malalamiko kwa kutumia nambari ya kumbukumbu na msimbo wa ufuatiliaji."),
  },
  "gateway.track.action": { en: "Check complaint stage", sw: r("Angalia hatua") },
  "intake.done.trackingCode": { en: "Tracking code (shown once)", sw: r("Msimbo wa ufuatiliaji (unaonyeshwa mara moja)") },
  "intake.done.trackingKeepSafe": {
    en: "Keep this tracking code safe or print this receipt. It is not stored in our database and will not be shown again.",
    sw: r("Hifadhi msimbo huu wa ufuatiliaji kwa usalama au uchapishe stakabadhi hii. Hauhifadhiwi kwenye hifadhidata yetu na hautaonyeshwa tena."),
  },
  "track.title": { en: "Track a complaint", sw: r("Fuatilia malalamiko") },
  "track.subtitle": {
    en: "Enter your complaint reference number and the tracking code from your receipt.",
    sw: r("Weka nambari ya kumbukumbu ya malalamiko na msimbo wa ufuatiliaji kutoka kwenye stakabadhi yako."),
  },
  "track.refLabel": { en: "Complaint reference", sw: r("Nambari ya kumbukumbu") },
  "track.refHint": { en: "For example, ACC/2026/00001", sw: r("Kwa mfano, ACC/2026/00001") },
  "track.codeLabel": { en: "Tracking code", sw: r("Msimbo wa ufuatiliaji") },
  "track.codeHint": { en: "The 10-character code from your receipt (for example, K7M2-9QXD-4H)", sw: r("Msimbo wa herufi 10 kutoka kwenye stakabadhi yako") },
  "track.submit": { en: "Check status", sw: r("Angalia hali") },
  "track.checking": { en: "Checking…", sw: r("Inaangalia…") },
  "track.errors.missingRef": { en: "Enter your complaint reference number.", sw: r("Weka nambari ya kumbukumbu.") },
  "track.errors.missingCode": { en: "Enter your tracking code.", sw: r("Weka msimbo wa ufuatiliaji.") },
  "track.errors.notFound": {
    en: "We could not match that reference number and tracking code. Check both values and try again.",
    sw: r("Hatukuweza kulinganisha nambari hiyo ya kumbukumbu na msimbo wa ufuatiliaji. Hakikisha zote mbili na ujaribu tena."),
  },
  "track.errors.rateLimit": {
    en: "Too many checks from this connection. Please wait a moment and try again.",
    sw: r("Majaribio mengi mno kutoka kwa muunganisho huu. Tafadhali subiri kidogo na ujaribu tena."),
  },
  "track.errors.unavailable": {
    en: "The complaint tracker is temporarily unavailable. Please try again shortly.",
    sw: r("Kifuatiliaji cha malalamiko hakipatikani kwa muda. Tafadhali jaribu tena baadaye."),
  },
  "track.result.stage": { en: "Current stage", sw: r("Hatua ya sasa") },
  "track.result.enteredAt": { en: "Stage updated", sw: r("Hatua ilisasishwa") },
  "track.result.nextStep": { en: "Next step", sw: r("Hatua inayofuata") },
  "track.stage.RECEIVED": { en: "Received", sw: r("Imepokelewa") },
  "track.stage.PRELIMINARY_INQUIRY": { en: "Preliminary inquiry", sw: r("Uchunguzi wa awali") },
  "track.stage.IHADR_MEDIATION": { en: "IHADR mediation", sw: r("Usuluhishi wa IHADR") },
  "track.stage.TRIBUNAL_PROSECUTION": { en: "Disciplinary Tribunal", sw: r("Mahakama ya Nidhamu") },
  "track.stage.CLOSED": { en: "Closed", sw: r("Imefungwa") },
  "track.next.received": {
    en: "Your complaint is registered and queued for initial review by the Commission.",
    sw: r("Malalamiko yako yamesajiliwa na yanasubiri ukaguzi wa awali na Tume."),
  },
  "track.next.preliminaryInquiry": {
    en: "The Commission is conducting a preliminary inquiry under Section 53 of the Advocates Act.",
    sw: r("Tume inafanya uchunguzi wa awali chini ya Kifungu cha 53 cha Sheria ya Mawakili."),
  },
  "track.next.ihadrMediation": {
    en: "The matter is in In-House Alternative Dispute Resolution (IHADR) mediation.",
    sw: r("Suala hili liko katika usuluhishi wa ndani wa IHADR."),
  },
  "track.next.tribunalProsecution": {
    en: "The matter has been referred to the Advocates Disciplinary Tribunal.",
    sw: r("Suala hili limepelekwa mbele ya Mahakama ya Nidhamu ya Mawakili."),
  },
  "track.next.closed": {
    en: "Proceedings on this file have concluded at the Commission.",
    sw: r("Shughuli za faili hili zimekamilika katika Tume."),
  },

  // ---------------------------------------------------------------- workstation: s.53 service
  "cases.service.title": { en: "Record service of notice (Section 53)" },
  "cases.service.roleNotice": { en: "Only State Counsel (COUNSEL) or SUPERVISOR may record Section 53 service." },
  "cases.service.servedAt": { en: "Date and time served (local EAT)" },
  "cases.service.method": { en: "Service method" },
  "cases.service.methodEmail": { en: "Email" },
  "cases.service.methodPost": { en: "Registered post" },
  "cases.service.methodPersonal": { en: "Personal service" },
  "cases.service.proofRef": { en: "Proof reference (waybill, email message ID, or affidavit ref)" },
  "cases.service.confirm": { en: "I confirm the notice was served on the date and by the method above." },
  "cases.service.submit": { en: "Record service of notice" },
  "cases.service.submitting": { en: "Recording service…" },
  "cases.service.errors.complaintId": { en: "Enter a valid complaint UUID in the case loader above." },
  "cases.service.errors.servedAt": { en: "Enter a valid date and time of service." },
  "cases.service.errors.proofRef": { en: "Enter a proof reference (up to 256 characters)." },
  "cases.service.errors.confirm": { en: "Tick the confirmation box before recording service." },
  "cases.service.recorded": { en: "Service recorded · s.53 due {due}" },
  "cases.service.conflict": { en: "Service was already recorded and cannot be overwritten." },
} as const satisfies Record<string, Entry>;

export type StringKey = keyof typeof STRINGS;

/** Type guard for keys built at runtime (for example `kpi.${field}` from an API response). */
export function isStringKey(key: string): key is StringKey {
  return Object.prototype.hasOwnProperty.call(STRINGS, key);
}

function format(template: string, vars?: Record<string, string | number>): string {
  if (!vars) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) =>
    Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : match,
  );
}

/** Resolves a string for a language; Sheng falls back to Kiswahili, then English. */
export function translate(lang: Lang, key: StringKey, vars?: Record<string, string | number>): string {
  const entry: Entry = STRINGS[key];
  const text =
    lang === "sheng"
      ? (entry.sheng?.text ?? entry.sw?.text ?? entry.en)
      : lang === "sw"
        ? (entry.sw?.text ?? entry.en)
        : entry.en;
  return format(text, vars);
}

/** English-only lookup for staff screens and Server Components. */
export function en(key: StringKey, vars?: Record<string, string | number>): string {
  return translate("en", key, vars);
}

/** True when a key has no Sheng text, so the UI is showing the Kiswahili draft instead. */
export function isShengFallback(key: StringKey): boolean {
  const entry: Entry = STRINGS[key];
  return entry.sheng === undefined && entry.sw !== undefined;
}

/** How many Kiswahili and Sheng drafts still await native-speaker review. */
export function countStringsNeedingReview(): { sw: number; sheng: number } {
  let sw = 0;
  let sheng = 0;
  for (const entry of Object.values(STRINGS) as Entry[]) {
    if (entry.sw?.needsReview && entry.sw.text) sw += 1;
    if (entry.sheng?.needsReview && entry.sheng.text) sheng += 1;
  }
  return { sw, sheng };
}

export type Translator = (key: StringKey, vars?: Record<string, string | number>) => string;

/** A translator bound to one language. */
export function translator(lang: Lang): Translator {
  return (key, vars) => translate(lang, key, vars);
}

// ------------------------------------------------------------------ language store
// Module-level and in memory only: the choice applies to the whole flow, survives step changes and
// is never persisted. This module imports no React hooks, so Server Components can use it too;
// client components read the store with
//   useSyncExternalStore(subscribeLanguage, getLanguage, getServerLanguage)
let currentLang: Lang = "en";
const langListeners = new Set<() => void>();

export function subscribeLanguage(listener: () => void): () => void {
  langListeners.add(listener);
  return () => {
    langListeners.delete(listener);
  };
}

export function getLanguage(): Lang {
  return currentLang;
}

export function getServerLanguage(): Lang {
  return "en";
}

export function setLanguage(next: Lang): void {
  if (next === currentLang) return;
  currentLang = next;
  if (typeof document !== "undefined") {
    document.documentElement.lang = next === "en" ? "en" : "sw";
  }
  for (const listener of langListeners) listener();
}

// ------------------------------------------------------------------ reference data
/** Constitution of Kenya, First Schedule: the 47 counties with their official codes. */
export const KENYA_COUNTIES: readonly { code: number; name: string }[] = [
  "Mombasa", "Kwale", "Kilifi", "Tana River", "Lamu", "Taita-Taveta", "Garissa", "Wajir", "Mandera",
  "Marsabit", "Isiolo", "Meru", "Tharaka-Nithi", "Embu", "Kitui", "Machakos", "Makueni", "Nyandarua",
  "Nyeri", "Kirinyaga", "Murang'a", "Kiambu", "Turkana", "West Pokot", "Samburu", "Trans Nzoia",
  "Uasin Gishu", "Elgeyo-Marakwet", "Nandi", "Baringo", "Laikipia", "Nakuru", "Narok", "Kajiado",
  "Kericho", "Bomet", "Kakamega", "Vihiga", "Bungoma", "Busia", "Siaya", "Kisumu", "Homa Bay",
  "Migori", "Kisii", "Nyamira", "Nairobi City",
].map((name, index) => ({ code: index + 1, name }));

/** Office routing ids accepted by core-go (`office_region_id`, default NAIROBI_HQ). */
export const OFFICE_REGIONS: readonly { id: string; name: string }[] = [
  { id: "NAIROBI_HQ", name: "Nairobi headquarters" },
  { id: "MOMBASA_REG", name: "Mombasa regional office" },
  { id: "KISUMU_REG", name: "Kisumu regional office" },
  { id: "NAKURU_REG", name: "Nakuru regional office" },
  { id: "ELDORET_REG", name: "Eldoret regional office" },
  { id: "NYERI_REG", name: "Nyeri regional office" },
  { id: "MERU_REG", name: "Meru regional office" },
  { id: "GARISSA_REG", name: "Garissa regional office" },
];

// ------------------------------------------------------------------ time (EAT)
const EAT_DATE_TIME = new Intl.DateTimeFormat("en-KE", {
  timeZone: "Africa/Nairobi",
  year: "numeric",
  month: "short",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

const EAT_DATE = new Intl.DateTimeFormat("en-KE", {
  timeZone: "Africa/Nairobi",
  year: "numeric",
  month: "short",
  day: "2-digit",
});

/** Formats an instant in Africa/Nairobi (EAT, UTC+3). Returns null for unparseable input. */
export function formatEat(value: string | number | Date, withTime = true): string | null {
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return null;
  return (withTime ? EAT_DATE_TIME : EAT_DATE).format(date);
}
