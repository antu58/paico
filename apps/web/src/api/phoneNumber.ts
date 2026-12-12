export type PhoneRegion = { id: string; callingCode: string; trunkPrefix?: string };

// Geographic calling codes and zero trunk prefixes from Google libphonenumber
// PhoneNumberMetadata.xml (Apache-2.0). Main regions for shared codes come first.
const metadata = `
AU:61:0 CW:599 FI:358:0 GB:44:0 GP:590:0 IT:39 MA:212:0 NO:47 RE:262:0 RU:7 SH:290 US:1
AC:247 AD:376 AE:971:0 AF:93:0 AG:1 AI:1 AL:355:0 AM:374:0 AO:244 AR:54:0 AS:1 AT:43:0
AW:297 AX:358:0 AZ:994:0 BA:387:0 BB:1 BD:880:0 BE:32:0 BF:226 BG:359:0 BH:973 BI:257 BJ:229
BL:590:0 BM:1 BN:673 BO:591:0 BQ:599 BR:55:0 BS:1 BT:975 BW:267 BY:375 BZ:501 CA:1
CC:61:0 CD:243:0 CF:236 CG:242 CH:41:0 CI:225 CK:682 CL:56 CM:237 CN:86 CO:57:0 CR:506
CU:53:0 CV:238 CX:61:0 CY:357 CZ:420 DE:49:0 DJ:253 DK:45 DM:1 DO:1 DZ:213:0 EC:593:0
EE:372 EG:20:0 EH:212:0 ER:291:0 ES:34 ET:251:0 FJ:679 FK:500 FM:691 FO:298 FR:33:0 GA:241
GD:1 GE:995:0 GF:594:0 GG:44:0 GH:233:0 GI:350 GL:299 GM:220 GN:224 GQ:240 GR:30 GT:502
GU:1 GW:245 GY:592 HK:852 HN:504 HR:385:0 HT:509 HU:36 ID:62:0 IE:353:0 IL:972:0 IM:44:0
IN:91:0 IO:246 IQ:964:0 IR:98:0 IS:354 JE:44:0 JM:1 JO:962:0 JP:81:0 KE:254:0 KG:996:0 KH:855:0
KI:686:0 KM:269 KN:1 KP:850:0 KR:82:0 KW:965 KY:1 KZ:7 LA:856:0 LB:961:0 LC:1 LI:423:0
LK:94:0 LR:231:0 LS:266 LT:370:0 LU:352 LV:371 LY:218:0 MC:377:0 MD:373:0 ME:382:0 MF:590:0 MG:261:0
MH:692 MK:389:0 ML:223 MM:95:0 MN:976:0 MO:853 MP:1 MQ:596:0 MR:222 MS:1 MT:356 MU:230
MV:960 MW:265:0 MX:52 MY:60:0 MZ:258 NA:264:0 NC:687 NE:227 NF:672 NG:234:0 NI:505 NL:31:0
NP:977:0 NR:674 NU:683 NZ:64:0 OM:968 PA:507 PE:51:0 PF:689 PG:675 PH:63:0 PK:92:0 PL:48
PM:508:0 PR:1 PS:970:0 PT:351 PW:680 PY:595:0 QA:974 RO:40:0 RS:381:0 RW:250:0 SA:966:0 SB:677
SC:248 SD:249:0 SE:46:0 SG:65 SI:386:0 SJ:47 SK:421:0 SL:232:0 SM:378 SN:221 SO:252:0 SR:597
SS:211:0 ST:239 SV:503 SX:1 SY:963:0 SZ:268 TA:290 TC:1 TD:235 TG:228 TH:66:0 TJ:992
TK:690 TL:670 TM:993 TN:216 TO:676 TR:90:0 TT:1 TV:688 TW:886:0 TZ:255:0 UA:380:0 UG:256:0
UY:598:0 UZ:998 VA:39 VC:1 VE:58:0 VG:1 VI:1 VN:84:0 VU:678 WF:681 WS:685 XK:383:0
YE:967:0 YT:262:0 ZA:27:0 ZM:260:0 ZW:263:0
`;

export const phoneRegions: PhoneRegion[] = metadata.trim().split(/\s+/).map(entry => {
  const [id, code, trunkPrefix] = entry.split(":");
  return { id, callingCode: `+${code}`, trunkPrefix };
});
const regionByCallingCode = [...phoneRegions].sort((a, b) => b.callingCode.length - a.callingCode.length);
export const defaultPhoneRegion = phoneRegions.find(region => region.id === "CN")!;

export type PhoneInput = { region: PhoneRegion; number: string };

export function splitPhoneInput(raw: string, region = defaultPhoneRegion): PhoneInput {
  const compact = raw.trim().replace(/[ ()-]/g, "");
  if (!/^\+[0-9]+$/.test(compact)) return { region, number: raw };
  const match = compact.startsWith(region.callingCode) ? region
    : regionByCallingCode.find(option => compact.startsWith(option.callingCode));
  if (!match || compact.length === match.callingCode.length) return { region, number: raw };
  return { region: match, number: compact.slice(match.callingCode.length) };
}

export function phoneIdentifier({region, number}: PhoneInput): string {
  const compact = number.trim().replace(/[ ()-]/g, "");
  if (compact.startsWith("+")) {
    if (/^\+861[3-9][0-9]{9}$/.test(compact)) return compact.slice(3);
    return /^\+[1-9][0-9]{7,14}$/.test(compact) ? compact : "";
  }
  if (!/^[0-9]+$/.test(compact)) return "";
  // Identity stores mainland mobile numbers without the +86 prefix.
  if (region.id === "CN") return /^1[3-9][0-9]{9}$/.test(compact) ? compact : "";
  const national = region.trunkPrefix && compact.startsWith(region.trunkPrefix)
    ? compact.slice(region.trunkPrefix.length) : compact;
  const international = region.callingCode + national;
  return /^\+[1-9][0-9]{7,14}$/.test(international) ? international : "";
}
