import { providerIcon } from "@/lib/provider-icons";

export function ProviderMark({ slug, name }: { slug: string; name: string }) {
  const icon = providerIcon(slug);
  const letters = name.slice(0, 2).toUpperCase();
  if (!icon) {
    return (
      <span aria-hidden="true"
        className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-gray-900 text-[13px] font-semibold tracking-wide text-white shadow-sm dark:bg-white dark:text-gray-900">
        {letters}
      </span>
    );
  }
  return (
    <span
      aria-hidden="true"
      className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-gray-200 shadow-sm dark:border-gray-700 ${
        icon.white ? "bg-gray-900" : "bg-white dark:bg-gray-900"
      }`}
    >
      <img src={`/providers/${icon.file}.svg`} alt="" loading="lazy" className="h-6 w-6 object-contain" />
    </span>
  );
}
