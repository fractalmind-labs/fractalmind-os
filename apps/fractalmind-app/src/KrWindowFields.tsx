import { MAX_SAMPLES } from "./kr-plan";

type Window = { samples: number; spanMinutes: string };

/** How many samples a KR needs, for goals whose Host measures them (#49). */
export default function KrWindowFields({
  value,
  onChange,
  t,
}: {
  value: Window | undefined;
  onChange: (value: Window | undefined) => void;
  t: (zh: string, en: string) => string;
}) {
  return (
    <>
      <label>
        {t("需要几次达标的测量", "Samples at the target")}
        <input
          type="number"
          min="1"
          max={MAX_SAMPLES}
          value={value?.samples ?? 1}
          onChange={(e) => {
            const samples = Math.floor(Number(e.target.value));
            onChange(
              samples > 1
                ? { samples, spanMinutes: value?.spanMinutes ?? "10080" }
                : undefined,
            );
          }}
        />
      </label>
      {value && (
        <>
          <label>
            {t("都在最近几天内", "All within the last days")}
            <input
              type="number"
              min="1"
              max="90"
              value={Number(value.spanMinutes) / 1440}
              onChange={(e) =>
                onChange({
                  ...value,
                  spanMinutes: String(
                    Math.floor(Number(e.target.value)) * 1440,
                  ),
                })
              }
            />
          </label>
          <small>
            {t(
              "每次测量都是一次新的执行，要另外确认权限和费用，也会用掉工具预算。",
              "Each sample is a new Run with its own authority and fee, and it uses tool budget.",
            )}
          </small>
        </>
      )}
    </>
  );
}
