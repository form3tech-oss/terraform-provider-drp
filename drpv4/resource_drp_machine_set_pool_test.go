package drpv4

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/pborman/uuid"
	"gitlab.com/rackn/provision/v4/api"
	"gitlab.com/rackn/provision/v4/models"
)

func TestMachineSetPoolSchema(t *testing.T) {
	r := NewMachineSetPoolResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", resp.Diagnostics)
	}

	attr := func(name string) schema.StringAttribute {
		t.Helper()
		a, ok := resp.Schema.Attributes[name].(schema.StringAttribute)
		if !ok {
			t.Fatalf("attribute %q missing or not a string", name)
		}
		return a
	}

	machineID := attr("machine_id")
	if !machineID.Optional || !machineID.Computed || machineID.DeprecationMessage != "" {
		t.Errorf("machine_id: want optional+computed and not deprecated, got %+v", machineID)
	}
	name := attr("name")
	if name.Required || !name.Optional || name.DeprecationMessage == "" {
		t.Errorf("name: want optional and deprecated, got %+v", name)
	}
	if address := attr("address"); !address.Computed || address.DeprecationMessage == "" {
		t.Errorf("address: want computed and deprecated, got %+v", address)
	}

	v, ok := r.(resource.ResourceWithConfigValidators)
	if !ok {
		t.Fatal("resource does not implement ConfigValidators")
	}
	if got := len(v.ConfigValidators(context.Background())); got != 1 {
		t.Errorf("want 1 config validator, got %d", got)
	}
}

func testAccClient(t *testing.T) *api.Client {
	t.Helper()
	endpoint := os.Getenv("RS_ENDPOINT")
	var (
		c   *api.Client
		err error
	)
	if token := os.Getenv("RS_TOKEN"); token != "" {
		c, err = api.TokenSession(endpoint, token)
	} else {
		user, pass, _ := strings.Cut(os.Getenv("RS_KEY"), ":")
		c, err = api.UserSession(endpoint, user, pass)
	}
	if err != nil {
		t.Fatalf("create DRP session: %s", err)
	}
	return c
}

// testAccCreateMachine creates a bare machine in DRP and returns it. The
// machine is deleted when the test ends, if it still exists.
func testAccCreateMachine(t *testing.T, name string) *models.Machine {
	t.Helper()
	c := testAccClient(t)
	m := &models.Machine{}
	m.Fill()
	m.Name = name
	m.Uuid = uuid.NewRandom()
	if err := c.CreateModel(m); err != nil {
		t.Fatalf("create machine %s: %s", name, err)
	}
	t.Cleanup(func() { _, _ = c.DeleteModel("machines", m.Uuid.String()) })
	return m
}

func testAccMachinePool(t *testing.T, id, want string) error {
	mo, err := testAccClient(t).GetModel("machines", id)
	if err != nil {
		return err
	}
	if got := mo.(*models.Machine).Pool; got != want {
		return fmt.Errorf("machine %s pool: want %q, got %q", id, want, got)
	}
	return nil
}

func testAccMachineSetPoolConfig(pool, lookup string) string {
	return fmt.Sprintf(`
		resource "drp_pool" "a" {
			pool_id = "%[1]s_a"
		}

		resource "drp_pool" "b" {
			pool_id = "%[1]s_b"
		}

		resource "drp_machine_set_pool" "test" {
			%[2]s
		}
	`, pool, lookup)
}

// testAccSetPoolMachine skips unless acceptance tests are enabled, then
// creates a machine for the test to move between pools.
func testAccSetPoolMachine(t *testing.T) (*models.Machine, string) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance tests skipped unless TF_ACC is set")
	}
	testAccPreCheck(t)
	suffix := accRandomSuffix(10)
	return testAccCreateMachine(t, "tfmachine-"+suffix), "tfpool_" + suffix
}

func TestAccResourceMachineSetPool_machineID(t *testing.T) {
	m, pool := testAccSetPoolMachine(t)
	id := m.Uuid.String()

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			return testAccMachinePool(t, id, "default")
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccMachineSetPoolConfig(pool, fmt.Sprintf(`
					machine_id = "%s"
					pool       = drp_pool.a.pool_id
				`, id)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("drp_machine_set_pool.test", "id", id),
					tfresource.TestCheckResourceAttr("drp_machine_set_pool.test", "machine_id", id),
					tfresource.TestCheckResourceAttr("drp_machine_set_pool.test", "name", m.Name),
					tfresource.TestCheckResourceAttr("drp_machine_set_pool.test", "pool", pool+"_a"),
					func(*terraform.State) error { return testAccMachinePool(t, id, pool+"_a") },
				),
			},
			{
				// Changing the pool must patch the machine in place.
				Config: testAccMachineSetPoolConfig(pool, fmt.Sprintf(`
					machine_id = "%s"
					pool       = drp_pool.b.pool_id
				`, id)),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("drp_machine_set_pool.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: func(*terraform.State) error { return testAccMachinePool(t, id, pool+"_b") },
			},
		},
	})
}

// Switching an existing resource from the deprecated name to machine_id must
// not replace it.
func TestAccResourceMachineSetPool_nameToMachineID(t *testing.T) {
	m, pool := testAccSetPoolMachine(t)
	id := m.Uuid.String()

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			return testAccMachinePool(t, id, "default")
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccMachineSetPoolConfig(pool, fmt.Sprintf(`
					name = "%s"
					pool = drp_pool.a.pool_id
				`, m.Name)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("drp_machine_set_pool.test", "id", id),
					tfresource.TestCheckResourceAttr("drp_machine_set_pool.test", "machine_id", id),
					func(*terraform.State) error { return testAccMachinePool(t, id, pool+"_a") },
				),
			},
			{
				Config: testAccMachineSetPoolConfig(pool, fmt.Sprintf(`
					machine_id = "%s"
					pool       = drp_pool.a.pool_id
				`, id)),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// Removing the resource after its machine was deleted outside Terraform must
// succeed and clean it out of state.
func TestAccResourceMachineSetPool_machineGone(t *testing.T) {
	m, pool := testAccSetPoolMachine(t)
	id := m.Uuid.String()

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccMachineSetPoolConfig(pool, fmt.Sprintf(`
					machine_id = "%s"
					pool       = drp_pool.a.pool_id
				`, id)),
			},
			{
				PreConfig: func() {
					if _, err := testAccClient(t).DeleteModel("machines", id); err != nil {
						t.Fatalf("delete machine %s: %s", id, err)
					}
				},
				Config: `
					resource "drp_pool" "a" {
						pool_id = "` + pool + `_a"
					}

					resource "drp_pool" "b" {
						pool_id = "` + pool + `_b"
					}
				`,
				Check: func(s *terraform.State) error {
					if _, ok := s.RootModule().Resources["drp_machine_set_pool.test"]; ok {
						return fmt.Errorf("drp_machine_set_pool.test still in state after its machine was deleted")
					}
					return nil
				},
			},
		},
	})
}

func TestMachineSetPoolSchemaRejectsEmptyLookup(t *testing.T) {
	ctx := context.Background()
	resp := &resource.SchemaResponse{}
	NewMachineSetPoolResource().Schema(ctx, resource.SchemaRequest{}, resp)

	for _, name := range []string{"machine_id", "name"} {
		a := resp.Schema.Attributes[name].(schema.StringAttribute)
		var diags diag.Diagnostics
		for _, v := range a.Validators {
			vresp := &validator.StringResponse{}
			v.ValidateString(ctx, validator.StringRequest{
				Path:        path.Root(name),
				ConfigValue: types.StringValue(""),
			}, vresp)
			diags.Append(vresp.Diagnostics...)
		}
		if !diags.HasError() {
			t.Errorf("%s: want an error for an empty value", name)
		}
	}
}

// testAccSetPoolResource returns the resource wired to the test DRP server,
// plus an empty state for it, so Read and Delete can be called directly.
func testAccSetPoolResource(t *testing.T, c *api.Client) (*machineSetPoolResource, tfsdk.State) {
	t.Helper()
	ctx := context.Background()
	r := &machineSetPoolResource{client: &Config{session: c}}
	resp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, resp)
	return r, tfsdk.State{
		Schema: resp.Schema,
		Raw:    tftypes.NewValue(resp.Schema.Type().TerraformType(ctx), nil),
	}
}

// State written before machine_id existed has no machine_id. Read must
// backfill it from id, so moving a config from name to machine_id plans no
// replacement.
func TestAccResourceMachineSetPool_readBackfillsMachineID(t *testing.T) {
	m, _ := testAccSetPoolMachine(t)
	id := m.Uuid.String()
	ctx := context.Background()
	r, state := testAccSetPoolResource(t, testAccClient(t))

	diags := state.Set(ctx, &machineSetPoolResourceModel{
		ID:        types.StringValue(id),
		MachineID: types.StringNull(),
		Name:      types.StringValue(m.Name),
		Pool:      types.StringValue("default"),
		Address:   types.StringNull(),
	})
	if diags.HasError() {
		t.Fatalf("build state: %v", diags)
	}

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	var got machineSetPoolResourceModel
	if diags := resp.State.Get(ctx, &got); diags.HasError() {
		t.Fatalf("get state: %v", diags)
	}
	if got.MachineID.ValueString() != id {
		t.Errorf("machine_id: want %q, got %q", id, got.MachineID.ValueString())
	}
	if got.Name.ValueString() != m.Name {
		t.Errorf("name: want %q, got %q", m.Name, got.Name.ValueString())
	}
}

// Delete must succeed when the machine is already gone, so Terraform can drop
// the resource from state even when it was not refreshed first.
func TestAccResourceMachineSetPool_deleteMachineGone(t *testing.T) {
	m, _ := testAccSetPoolMachine(t)
	id := m.Uuid.String()
	ctx := context.Background()
	c := testAccClient(t)
	r, state := testAccSetPoolResource(t, c)

	diags := state.Set(ctx, &machineSetPoolResourceModel{
		ID:        types.StringValue(id),
		MachineID: types.StringValue(id),
		Name:      types.StringValue(m.Name),
		Pool:      types.StringValue("default"),
		Address:   types.StringNull(),
	})
	if diags.HasError() {
		t.Fatalf("build state: %v", diags)
	}
	if _, err := c.DeleteModel("machines", id); err != nil {
		t.Fatalf("delete machine %s: %s", id, err)
	}

	resp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("delete with machine gone: %v", resp.Diagnostics)
	}
}
