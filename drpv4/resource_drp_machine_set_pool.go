package drpv4

/*
 * Copyright RackN 2020
 */

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"gitlab.com/rackn/jp"
	"gitlab.com/rackn/provision/v4/models"
)

const (
	machineSetPoolNameDeprecation    = "Use machine_id instead. The name attribute will be removed in a future major release."
	machineSetPoolAddressDeprecation = "The address attribute is deprecated and will be removed in a future major release."
)

var (
	_ resource.Resource                     = (*machineSetPoolResource)(nil)
	_ resource.ResourceWithConfigValidators = (*machineSetPoolResource)(nil)
)

type machineSetPoolResource struct {
	client *Config
}

func NewMachineSetPoolResource() resource.Resource {
	return &machineSetPoolResource{}
}

func (r *machineSetPoolResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "drp_machine_set_pool"
}

func (r *machineSetPoolResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(
			path.MatchRoot("machine_id"),
			path.MatchRoot("name"),
		),
	}
}

func (r *machineSetPoolResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				Description:         "Machine UUID.",
				MarkdownDescription: "Machine UUID.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"machine_id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "UUID of the Digital Rebar machine to move into the pool.",
				MarkdownDescription: "UUID of the Digital Rebar machine to move into the pool.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"pool": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("default"),
				Description:         "Which pool to add the machine to.",
				MarkdownDescription: "Which pool to add the machine to.",
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Machine name. Deprecated: " + machineSetPoolNameDeprecation,
				MarkdownDescription: "Machine name. **Deprecated:** " + machineSetPoolNameDeprecation,
				DeprecationMessage:  machineSetPoolNameDeprecation,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"address": schema.StringAttribute{
				Computed:            true,
				Description:         "Digital Rebar Machine.Address. Deprecated: " + machineSetPoolAddressDeprecation,
				MarkdownDescription: "Digital Rebar Machine.Address. **Deprecated:** " + machineSetPoolAddressDeprecation,
				DeprecationMessage:  machineSetPoolAddressDeprecation,
			},
		},
	}
}

func (r *machineSetPoolResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureResourceClient(req, resp)
}

type machineSetPoolResourceModel struct {
	ID        types.String `tfsdk:"id"`
	MachineID types.String `tfsdk:"machine_id"`
	Pool      types.String `tfsdk:"pool"`
	Name      types.String `tfsdk:"name"`
	Address   types.String `tfsdk:"address"`
}

// resolveMachine finds the machine by machine_id, falling back to the
// deprecated name lookup when machine_id is not set.
func (r *machineSetPoolResource) resolveMachine(ctx context.Context, m *machineSetPoolResourceModel) (*models.Machine, error) {
	if id := m.MachineID.ValueString(); id != "" {
		mo, err := r.client.session.GetModel("machines", id)
		if err != nil {
			return nil, fmt.Errorf("unable to get machine %s: %w", id, err)
		}
		return mo.(*models.Machine), nil
	}

	name := m.Name.ValueString()
	tflog.Warn(ctx, "looking up machine by deprecated name attribute; use machine_id instead", map[string]interface{}{"name": name})
	mo, err := r.client.session.ListModel("machines", "Name", name)
	if err != nil {
		return nil, fmt.Errorf("unable to get machine %s: %w", name, err)
	}
	if len(mo) != 1 {
		return nil, fmt.Errorf("unable to get machine %s: expected exactly one match, found %d", name, len(mo))
	}
	return mo[0].(*models.Machine), nil
}

// setPool patches the machine's pool.
func (r *machineSetPoolResource) setPool(uuid, pool string) (*models.Machine, error) {
	var patcher jp.Patcher
	patcher.Replace(jp.Ptr("/Pool"), pool)
	patch, err := patcher.Patch()
	if err != nil {
		return nil, fmt.Errorf("build patch: %w", err)
	}
	mr := &models.Machine{}
	if err := r.client.session.Req().Patch(patch).UrlFor("machines", uuid).Do(mr); err != nil {
		return nil, fmt.Errorf("error setting pool %s: %w", pool, err)
	}
	return mr, nil
}

func (r *machineSetPoolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if r.client == nil {
		return
	}
	var plan machineSetPoolResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	pool := plan.Pool.ValueString()
	if pool == "" {
		pool = "default"
	}

	machineObject, err := r.resolveMachine(ctx, &plan)
	if err != nil {
		resp.Diagnostics.AddError("Machine lookup failed", err.Error())
		return
	}
	uuid := machineObject.Uuid.String()
	tflog.Debug(ctx, "resolved machine", map[string]interface{}{"uuid": uuid, "address": machineObject.Address.String()})

	plan.ID = types.StringValue(uuid)
	plan.MachineID = types.StringValue(uuid)
	plan.Name = types.StringValue(machineObject.Name)

	if machineObject.Pool != pool {
		if _, err := r.setPool(uuid, pool); err != nil {
			resp.Diagnostics.AddError("Set pool failed", err.Error())
			return
		}
	}

	if !r.readMachineSetPool(ctx, &plan, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("Set pool failed", fmt.Sprintf("machine %s disappeared after setting pool", uuid))
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *machineSetPoolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.client == nil {
		return
	}
	var state machineSetPoolResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.readMachineSetPool(ctx, &state, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.State.RemoveResource(ctx)
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// readMachineSetPool refreshes computed attributes from the machine. It
// returns false when the machine no longer exists or the read failed.
func (r *machineSetPoolResource) readMachineSetPool(_ context.Context, m *machineSetPoolResourceModel, diags *diag.Diagnostics) bool {
	uuid := m.ID.ValueString()
	if uuid == "" {
		return false
	}
	mo, err := r.client.session.GetModel("machines", uuid)
	if err != nil {
		if !isNotFound(err) {
			diags.AddError("Read failed", fmt.Sprintf("error reading machine set pool: %s", err))
		}
		return false
	}
	machineObject := mo.(*models.Machine)
	// Backfill machine_id for state written before the attribute existed.
	if m.MachineID.IsNull() || m.MachineID.IsUnknown() || m.MachineID.ValueString() == "" {
		m.MachineID = types.StringValue(uuid)
	}
	if m.Name.IsNull() || m.Name.IsUnknown() {
		m.Name = types.StringValue(machineObject.Name)
	}
	m.Pool = types.StringValue(machineObject.Pool)
	m.Address = types.StringValue(machineObject.Address.String())
	return true
}

func (r *machineSetPoolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if r.client == nil {
		return
	}
	var plan, state machineSetPoolResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = state.ID
	plan.MachineID = state.ID
	uuid := state.ID.ValueString()

	pool := plan.Pool.ValueString()
	if pool == "" {
		pool = "default"
	}
	if pool != state.Pool.ValueString() {
		if _, err := r.setPool(uuid, pool); err != nil {
			resp.Diagnostics.AddError("Set pool failed", err.Error())
			return
		}
	}

	if !r.readMachineSetPool(ctx, &plan, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("Update failed", fmt.Sprintf("machine %s not found", uuid))
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *machineSetPoolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.client == nil {
		return
	}
	var state machineSetPoolResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	uuid := state.ID.ValueString()
	if uuid == "" {
		return
	}

	// If the machine is already gone there is nothing to reset: return without
	// error so Terraform drops the resource from state.
	if _, err := r.client.session.GetModel("machines", uuid); err != nil {
		if isNotFound(err) {
			tflog.Info(ctx, "machine no longer exists; removing drp_machine_set_pool from state", map[string]interface{}{"uuid": uuid})
			return
		}
		resp.Diagnostics.AddError("Delete failed", fmt.Sprintf("error reading machine %s: %s", uuid, err))
		return
	}

	mr, err := r.setPool(uuid, "default")
	if err != nil {
		if isNotFound(err) {
			tflog.Info(ctx, "machine no longer exists; removing drp_machine_set_pool from state", map[string]interface{}{"uuid": uuid})
			return
		}
		resp.Diagnostics.AddError("Delete failed", err.Error())
		return
	}
	if mr.Pool != "default" {
		resp.Diagnostics.AddError("Delete failed", fmt.Sprintf("could not set default pool for %s", uuid))
	}
}
