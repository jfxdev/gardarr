import logo from "@/assets/img/logo/logo.png";

export function BrandWordmark() {
  return (
    <div className="inline-flex items-center gap-3">
      <img src={logo} alt="" width={64} height={64} className="[image-rendering:pixelated]" />
      <span className="text-4xl font-semibold tracking-tight">Gardarr</span>
    </div>
  );
}
