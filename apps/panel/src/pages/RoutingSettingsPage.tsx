import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { RoutingSettingsSection } from "@/components/routing-settings";
import { PageTabs, routeTabs } from "@/components/ui/page-tabs";

export default function RoutingSettingsPage() {
  return (
    <div className="page-stack">
      <PanelPageHeader title="Routing" />
      <PageTabs tabs={routeTabs} />
      <RoutingSettingsSection />
    </div>
  );
}
