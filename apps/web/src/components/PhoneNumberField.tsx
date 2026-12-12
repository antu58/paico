import { useId, useState, type Ref } from "react";
import { Check, ChevronDown } from "lucide-react";
import { phoneRegions, splitPhoneInput, type PhoneInput } from "../api/phoneNumber";
import { Modal } from "./overlays";

type Translate = (zh: string, en: string) => string;
const chineseNames = new Intl.DisplayNames("zh-CN", {type: "region"});
const englishNames = new Intl.DisplayNames("en", {type: "region"});
const names = (id: string) => id === "CN"
  ? ["中国大陆", "Mainland China"] as const
  : [chineseNames.of(id) || id, englishNames.of(id) || id] as const;

export function PhoneNumberField({label, value, onChange, disabled, t, inputRef}: {
  label: string;
  value: PhoneInput;
  onChange: (value: PhoneInput) => void;
  disabled: boolean;
  t: Translate;
  inputRef?: Ref<HTMLInputElement>;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const pickerTitle = t("选择国家或地区", "Choose country or region");
  const term = query.trim().toLocaleLowerCase();
  const regions = open ? phoneRegions.map(region => ({region, name: t(...names(region.id))}))
    .filter(({region}) => [...names(region.id), region.id, region.callingCode]
      .some(option => option.toLocaleLowerCase().includes(term)))
    .sort((a, b) => Number(b.region.id === value.region.id) - Number(a.region.id === value.region.id)
      || a.name.localeCompare(b.name, t("zh-CN", "en"))) : [];

  return <div className="field phone-number-field">
    <label htmlFor={id}>{label}</label>
    <div className="phone-input-row">
      <button type="button" className="secondary" disabled={disabled} aria-haspopup="dialog"
        aria-label={`${pickerTitle} · ${t(...names(value.region.id))} ${value.region.callingCode}`}
        onClick={() => { setQuery(""); setOpen(true); }}>
        {value.region.callingCode}<ChevronDown size={14} aria-hidden="true" />
      </button>
      <input id={id} ref={inputRef} type="tel" inputMode="tel" autoComplete="tel-national"
        value={value.number} disabled={disabled} onChange={e => onChange(splitPhoneInput(e.target.value, value.region))} />
    </div>
    {open && <Modal title={pickerTitle} close={() => setOpen(false)} closeLabel={t("关闭", "Close")} className="phone-region-picker">
      <input type="search" autoFocus value={query} onChange={e => setQuery(e.target.value)}
        aria-label={t("搜索国家、地区或区号", "Search countries, regions, or calling codes")}
        placeholder={t("搜索国家、地区或区号", "Search countries, regions, or calling codes")} />
      <div className="phone-region-options" role="group" aria-label={t("国家和地区", "Countries and regions")}>
        {regions.map(({region, name}) => <button type="button" key={region.id} aria-pressed={region.id === value.region.id}
          onClick={() => { onChange({region, number: value.number}); setOpen(false); }}>
          <span>{name}</span><span className="phone-region-code">{region.callingCode}</span>
          {region.id === value.region.id && <Check size={15} aria-hidden="true" />}
        </button>)}
        {!regions.length && <p role="status">{t("未找到匹配的国家或地区", "No matching countries or regions")}</p>}
      </div>
    </Modal>}
  </div>;
}
